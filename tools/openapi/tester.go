package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const defaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var safeMangaReadRPCs = map[string]bool{
	"ComicDetail":         true,
	"ClassPage":           true,
	"HomeHot":             true,
	"HomeFans":            true,
	"Search":              true,
	"GetImageIndex":       true,
	"ImageToken":          true,
	"AllLabel":            true,
	"GetRankInfo":         true,
	"GetComicInfo":        true,
	"GetEpisodeBuyInfo":   true,
	"ListFavorite":        true,
	"ListHistory":         true,
	"GetCoupons":          true,
	"GetPoint":            true,
	"ShopList":            true,
	"GetShopDetail":       true,
	"GetSeasonInfo":       true,
	"SeasonInfo":          true,
	"GetBanner":           true,
	"GetRecommend":        true,
	"GetClockInInfo":      true,
	"GetLightCardInfo":    true,
	"GetCards":            true,
	"GetUserInfo":         true,
	"GetUserDiscount":     true,
	"GetAutoBuyStatus":    true,
	"GetComicInfos":       true,
	"EpisodeInfo":         true,
	"GetEpisodeInfo":      true,
	"GetUserReadHistory":  true,
	"GetPointShop":        true,
	"GetCurrentSeason":    true,
	"GetUserPoint":        true,
	"GetUserCoupons":      true,
	"GetUserFreeTicket":   true,
	"GetWaitFreeInfo":     true,
	"GetActivityProgress": true,
	"GetUserCard":         true,
	"GetLightCard":        true,
}

var mutatingTokens = map[string]bool{
	"exit": true, "logout": true, "del": true, "delete": true, "remove": true,
	"clear": true, "revoke": true, "buy": true, "pay": true, "charge": true,
	"coin": true, "like": true, "triple": true, "add": true, "send": true,
	"publish": true, "create": true, "modify": true, "update": true, "set": true,
	"edit": true, "report": true, "appeal": true, "ban": true, "silent": true,
	"block": true, "follow": true, "unfollow": true, "vote": true, "clockin": true,
	"checkin": true, "lottery": true, "open": true, "close": true, "start": true,
	"stop": true, "upload": true, "submit": true, "register": true, "sms": true,
	"login": true, "qrcode": true, "teenager": true, "contract": true, "receive": true,
	"claim": true, "exchange": true, "bind": true, "unbind": true, "cancel": true,
	"destroy": true, "apply": true, "share": true, "heartbeat": true, "h5": true,
	"thumbup": true, "dislike": true, "rename": true, "move": true, "copy": true,
	"clean": true, "sort": true, "top": true, "pin": true, "mark": true,
	"ack": true, "sign": true, "preupload": true, "reward": true, "post": true,
	"reply": true, "comment": true, "do": true, "action": true, "operate": true,
	"verify": true, "check": true, "refresh": true, "confirm": true, "grant": true,
	"draw": true, "join": true, "leave": true, "quit": true, "kick": true,
	"mute": true, "unmute": true, "subscribe": true, "unsubscribe": true,
}

var reSplitNonAlnum = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// ClassifyEndpointSafety decides whether an endpoint is SAFE_READ or MUTATING_OR_AUTH.
func ClassifyEndpointSafety(ep *Endpoint) string {
	// Manga twirp RPC allowlist
	if ep.Host == "manga.bilibili.com" && strings.Contains(ep.Path, "/twirp/") {
		seg := ep.Path[strings.LastIndex(ep.Path, "/")+1:]
		if safeMangaReadRPCs[seg] {
			return "SAFE_READ"
		}
		return "MUTATING_OR_AUTH"
	}

	// Non-GET methods are mutating/auth unless explicitly allowlisted above
	if ep.Method != http.MethodGet {
		return "MUTATING_OR_AUTH"
	}

	// Module-level safety guards for GETs that trigger side effects or auth flows
	if ep.Module == "login" && !strings.Contains(ep.Path, "/nav") &&
		!strings.Contains(ep.Path, "/stat") &&
		!strings.Contains(ep.Path, "/info") &&
		!strings.Contains(ep.Path, "/coin") &&
		!strings.Contains(ep.Path, "/exp") &&
		!strings.Contains(ep.Path, "/notice") {
		return "MUTATING_OR_AUTH"
	}
	if ep.RequireCSRF {
		return "MUTATING_OR_AUTH"
	}

	// Tokenize path segments and camelCase
	for _, tok := range reSplitNonAlnum.Split(strings.ToLower(ep.Path), -1) {
		if tok == "" {
			continue
		}
		// Keep explicit safe read endpoints like /x/msgfeed/reply, /x/v2/reply/..., /x/article/view
		if tok == "reply" && (strings.Contains(ep.Path, "msgfeed") || strings.Contains(ep.Path, "v2/reply") || strings.Contains(ep.Path, "reply/")) {
			continue
		}
		if tok == "coin" && (strings.Contains(ep.Path, "getCoin") || strings.Contains(ep.Path, "coin/log") || strings.Contains(ep.Path, "relation/stat") || strings.Contains(ep.Path, "coins")) {
			continue
		}
		if tok == "check" && (strings.Contains(ep.Path, "check_token") || strings.Contains(ep.Path, "check_nickname")) {
			continue
		}
		if mutatingTokens[tok] {
			return "MUTATING_OR_AUTH"
		}
	}

	// Check Chinese mutating verbs in title
	for _, kw := range []string{"注销", "退出", "删除", "清空", "购买", "支付", "充值", "充电", "投币", "点赞", "点踩", "三连", "收藏夹操作", "新建", "修改", "编辑", "举报", "投诉", "封禁", "禁言", "拉黑", "关注(", "取关", "投票", "签到", "抽奖", "开启", "关闭", "开播", "停播", "上传", "投稿", "注册", "登录", "刷新Cookie", "上报", "发送", "转发", "评论操作", "裁决", "众裁投票"} {
		if strings.Contains(ep.Title, kw) {
			return "MUTATING_OR_AUTH"
		}
	}

	return "SAFE_READ"
}

type RunnerConfig struct {
	Cookie       string
	DedeUserID   string
	OwnArchiveID string
	Delay        time.Duration
	ModuleFilter string
	OnlyOps      map[string]bool
	Timeout      time.Duration
}

func ParseCookieField(cookie, key string) string {
	for _, part := range strings.Split(cookie, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && k == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func RunLiveTests(endpoints []*Endpoint, cfg RunnerConfig) (*TestReport, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	if cfg.Delay <= 0 {
		cfg.Delay = 180 * time.Millisecond
	}
	client := &http.Client{
		Timeout: cfg.Timeout,
		// Don't auto-follow external redirects blindly, though standard 302 within bili is okay
	}

	var signer *WbiSigner
	if cfg.Cookie != "" {
		var err error
		signer, err = FetchWbiKeys(client, cfg.Cookie)
		if err != nil {
			fmt.Printf("WARN: failed to fetch WBI keys: %v\n", err)
		} else {
			fmt.Printf("WBI keys loaded successfully (mixin len=%d)\n", len(signer.MixinKey))
		}
		if cfg.OwnArchiveID == "" {
			cfg.OwnArchiveID = fetchOwnArchiveID(client, cfg.Cookie)
		}
	}

	report := &TestReport{
		GeneratedAt: time.Now().Format(time.RFC3339),
		Summary: TestSummary{
			ByCategory: make(map[string]int),
		},
	}

	for i, ep := range endpoints {
		if cfg.ModuleFilter != "" && ep.Module != cfg.ModuleFilter {
			continue
		}
		if len(cfg.OnlyOps) > 0 && !cfg.OnlyOps[ep.ID] {
			continue
		}

		safety := ClassifyEndpointSafety(ep)
		report.Summary.TotalEndpoints++
		if safety == "SAFE_READ" {
			report.Summary.SafeReadTotal++
		} else {
			report.Summary.MutatingTotal++
		}

		res := testOneEndpoint(client, signer, ep, safety, cfg)
		report.Results = append(report.Results, res)
		report.Summary.ByCategory[res.Category]++

		switch res.Category {
		case "passed":
			report.Summary.Passed++
		case "fixed_by_wbi":
			report.Summary.FixedByWbi++
		case "dry_probe_alive":
			report.Summary.DryProbeAlive++
		case "app_auth_required":
			report.Summary.AppAuthReq++
		case "role_gated":
			report.Summary.RoleGated++
		case "template_only":
			report.Summary.TemplateOnly++
		case "login_or_risk":
			report.Summary.LoginOrRisk++
		case "stale_or_param":
			report.Summary.StaleOrParam++
		case "dead_or_404":
			report.Summary.DeadOr404++
		case "network_error":
			report.Summary.NetworkError++
		}

		if (i+1)%50 == 0 {
			fmt.Printf("Progress: %d/%d endpoints tested...\n", i+1, len(endpoints))
		}

		if res.HTTPStatus == 412 || (res.BiliCode != nil && (*res.BiliCode == -509 || *res.BiliCode == -799)) {
			time.Sleep(2 * time.Second)
		} else {
			time.Sleep(cfg.Delay)
		}
	}

	return report, nil
}

func testOneEndpoint(client *http.Client, signer *WbiSigner, ep *Endpoint, safety string, cfg RunnerConfig) TestResult {
	start := time.Now()
	res := TestResult{
		OperationID: ep.ID,
		Module:      ep.Module,
		DocFile:     ep.DocFile,
		Title:       ep.Title,
		Method:      ep.Method,
		URL:         ep.RawURL,
		SafetyClass: safety,
		Deprecated:  ep.Deprecated,
	}

	if strings.Contains(ep.Path, "/{data}.bin") || strings.Contains(ep.Path, "/{correspondPath}") {
		res.Category = "template_only"
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}

	if safety == "MUTATING_OR_AUTH" {
		// Dry-probe WITHOUT Cookie, CSRF, or access_key
		req, err := buildDryProbeRequest(ep)
		if err != nil {
			res.Category = "network_error"
			res.Error = err.Error()
			res.DurationMs = time.Since(start).Milliseconds()
			return res
		}
		execAndClassify(client, req, ep, &res, true)
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}

	// SAFE_READ test
	useWbi := ep.RequireWbi && signer != nil
	req, finalURL, err := buildSafeReadRequest(ep, cfg, signer, useWbi)
	if err != nil {
		res.Category = "network_error"
		res.Error = err.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	res.UsedWbi = useWbi
	res.URL = redactSecrets(finalURL, cfg.DedeUserID, cfg.OwnArchiveID)
	execAndClassify(client, req, ep, &res, false)

	// Auto-retry with WBI if it looks like missing WBI caused rejection (-352, -403, -412, v_voucher)
	if !useWbi && signer != nil && ep.Method == http.MethodGet &&
		(res.Category == "login_or_risk" || res.HTTPStatus == 412 || (res.BiliCode != nil && (*res.BiliCode == -352 || *res.BiliCode == -403 || *res.BiliCode == -412))) {
		time.Sleep(300 * time.Millisecond)
		req2, finalURL2, err2 := buildSafeReadRequest(ep, cfg, signer, true)
		if err2 == nil {
			var res2 TestResult
			res2.OperationID = ep.ID
			res2.Method = ep.Method
			res2.UsedWbi = true
			execAndClassify(client, req2, ep, &res2, false)
			if res2.Category == "passed" {
				res2.Module = ep.Module
				res2.DocFile = ep.DocFile
				res2.Title = ep.Title
				res2.SafetyClass = safety
				res2.Deprecated = ep.Deprecated
				res2.NeedsWbi = true
				res2.Category = "fixed_by_wbi"
				res2.URL = redactSecrets(finalURL2, cfg.DedeUserID, cfg.OwnArchiveID)
				res2.DurationMs = time.Since(start).Milliseconds()
				return res2
			}
		}
	}

	res.DurationMs = time.Since(start).Milliseconds()
	return res
}

func buildDryProbeRequest(ep *Endpoint) (*http.Request, error) {
	targetURL := fmt.Sprintf("%s://%s%s", ep.Scheme, ep.Host, expandPathPlaceholders(ep.Path))
	var body io.Reader
	if ep.Method == http.MethodPost || ep.Method == http.MethodPut {
		if ep.BodyType == "application/json" {
			body = strings.NewReader("{}")
		} else {
			body = strings.NewReader("")
		}
	}
	req, err := http.NewRequest(ep.Method, targetURL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Referer", "https://www.bilibili.com/")
	if ep.BodyType == "application/json" {
		req.Header.Set("Content-Type", "application/json")
	} else if ep.Method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req, nil
}

func buildSafeReadRequest(ep *Endpoint, cfg RunnerConfig, signer *WbiSigner, applyWbi bool) (*http.Request, string, error) {
	basePath := expandPathPlaceholders(ep.Path)
	baseURL := fmt.Sprintf("%s://%s%s", ep.Scheme, ep.Host, basePath)
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, "", err
	}

	params := make(map[string]string)
	headers := map[string]string{
		"User-Agent": defaultUserAgent,
		"Referer":    "https://www.bilibili.com/",
		"Origin":     "https://www.bilibili.com",
	}
	if ep.Host == "api.live.bilibili.com" {
		headers["Referer"] = "https://live.bilibili.com/"
		headers["Origin"] = "https://live.bilibili.com"
	} else if ep.Host == "manga.bilibili.com" {
		headers["Referer"] = "https://manga.bilibili.com/"
		headers["Origin"] = "https://manga.bilibili.com"
	}

	var rawBody string
	contentType := ""

	// 1. Seed from inline query in blockquote URL
	for k, v := range ep.InlineQuery {
		params[k] = substituteSafeValue(k, v, ep, cfg)
	}

	// 2. Seed from matching curl example if available
	if ce := pickCurlExample(ep); ce != nil {
		if ceURL, err := url.Parse(ce.URL); err == nil {
			for k, vals := range ceURL.Query() {
				if len(vals) > 0 {
					params[k] = substituteSafeValue(k, vals[0], ep, cfg)
				}
			}
		}
		for _, kv := range ce.QueryParams {
			params[kv[0]] = substituteSafeValue(kv[0], kv[1], ep, cfg)
		}
		for k, v := range ce.Headers {
			if !strings.EqualFold(k, "Cookie") {
				headers[k] = v
			}
		}
		if ce.HasRawBody && ce.RawBody != "" {
			rawBody = ce.RawBody
			contentType = ce.ContentType
			if contentType == "" && strings.HasPrefix(strings.TrimSpace(rawBody), "{") {
				contentType = "application/json"
			}
		} else if len(ce.FormParams) > 0 && ep.Method == http.MethodPost {
			vals := url.Values{}
			for _, kv := range ce.FormParams {
				vals.Set(kv[0], substituteSafeValue(kv[0], kv[1], ep, cfg))
			}
			rawBody = vals.Encode()
			contentType = "application/x-www-form-urlencoded"
		}
	}

	// 3. Fill missing required params with safe public defaults
	for _, p := range ep.QueryParams {
		if p.Required && params[p.Name] == "" {
			if p.Name == "w_rid" || p.Name == "wts" || p.Name == "sign" {
				continue
			}
			if def := defaultParamValue(p.Name, ep, cfg); def != "" {
				params[p.Name] = def
			}
		}
	}
	if ep.Path == "/pgc/view/web/season" && params["season_id"] == "" && params["ep_id"] == "" {
		params["season_id"] = "28615"
	}
	if ep.Path == "/x/web-frontend/mathjax/tex" && params["formula"] == "" {
		params["formula"] = "E=mc^2"
	}
	if ep.Path == "/pugv/player/web/playurl" && params["fnval"] == "" {
		params["fnval"] = "16"
	}
	if ep.Module == "danmaku" && strings.HasSuffix(ep.Path, "/seg.so") {
		if params["oid"] == "" || params["oid"] == "85440373" {
			params["oid"] = "146044693"
		}
		if params["segment_index"] == "" {
			params["segment_index"] = "1"
		}
	}
	if ep.Path == "/room/v1/Room/get_status_info_by_uids" {
		params["uids[]"] = "2"
	}
	if ep.Path == "/xlive/web-room/v1/index/getRoomBaseInfo" {
		params["room_ids"] = "21452505"
		params["req_biz"] = "video"
	}
	if ep.Path == "/xlive/app-room/v2/guardTab/topListNew" {
		params["roomid"] = "21452505"
		params["ruid"] = "21452505"
		params["page"] = "1"
		params["page_size"] = "10"
	}
	if ep.Path == "/xlive/general-interface/v1/guard/GuardActive" {
		params["ruid"] = "21452505"
		params["platform"] = "web"
	}
	if ep.Path == "/xlive/revenue/v1/giftStream/getReceivedGiftStreamNextList" {
		params["limit"] = "20"
		params["coin_type"] = "0"
		params["begin_time"] = time.Now().AddDate(0, 0, -7).Format("2006-01-02")
	}
	if ep.Path == "/link_setting/v1/link_setting/get_msg_dnd" && cfg.DedeUserID != "" {
		params["own_uid"] = cfg.DedeUserID
	}
	if ep.Path == "/x/relation/tag" {
		params["tagid"] = "0"
		delete(params, "order_type")
	}
	if ep.Path == "/x/relation/followings/search" && cfg.DedeUserID != "" {
		params["vmid"] = cfg.DedeUserID
		params["name"] = "a"
	}
	if ep.Path == "/x/player/wbi/playurl" {
		params["bvid"] = "BV117411r7R1"
		params["cid"] = "146044693"
		params["qn"] = "64"
		params["fnval"] = "16"
		delete(params, "avid")
	}
	if ep.Path == "/x/web/archive/videos" && cfg.OwnArchiveID != "" {
		params["aid"] = cfg.OwnArchiveID
	}
	if ep.Host == "manga.bilibili.com" && ep.Method == http.MethodPost {
		params["device"] = "pc"
		params["platform"] = "web"
		if ep.Path == "/twirp/user.v1.User/GetCoupons" && rawBody == "" {
			rawBody = `{"pageNum":1,"pageSize":20}`
			contentType = "application/json"
		}
	}

	// Strip stale w_rid/wts/sign from examples so fresh signing applies
	delete(params, "w_rid")
	delete(params, "wts")
	if ep.RequireApp && !ep.RequireCookie {
		delete(params, "sign")
		if params["appkey"] == "" || strings.EqualFold(params["appkey"], "xxx") {
			params = AppSign(params, "", "")
		} else if params["appkey"] == "1d8b6e7d45233436" {
			params = AppSign(params, "1d8b6e7d45233436", "560c52ccd288fed045859ed18bffd973")
		}
	}

	if applyWbi && signer != nil {
		params = signer.SignParams(params)
	}

	// Build query string preserving WBI encoding rules
	if len(params) > 0 {
		keys := make([]string, 0, len(params))
		for k := range params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var qb strings.Builder
		for i, k := range keys {
			if i > 0 {
				qb.WriteByte('&')
			}
			qb.WriteString(encodeURIComponentUpper(k))
			qb.WriteByte('=')
			qb.WriteString(encodeURIComponentUpper(params[k]))
		}
		u.RawQuery = qb.String()
	}

	var bodyReader io.Reader
	if ep.Method == http.MethodPost {
		if rawBody == "" && ep.BodyType == "application/json" {
			rawBody = buildDefaultJSONBody(ep, cfg)
			contentType = "application/json"
		}
		if rawBody != "" {
			bodyReader = bytes.NewBufferString(rawBody)
		}
	}

	req, err := http.NewRequest(ep.Method, u.String(), bodyReader)
	if err != nil {
		return nil, "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if cfg.Cookie != "" {
		req.Header.Set("Cookie", cfg.Cookie)
	}
	return req, u.String(), nil
}

func pickCurlExample(ep *Endpoint) *CurlExample {
	if len(ep.CurlExamples) == 0 {
		return nil
	}
	for i := range ep.CurlExamples {
		if strings.Contains(ep.CurlExamples[i].URL, ep.Path) {
			return &ep.CurlExamples[i]
		}
	}
	return &ep.CurlExamples[0]
}

func expandPathPlaceholders(p string) string {
	r := strings.NewReplacer(
		"{cid}", "146044693",
		"{data}", "146044693",
		"{correspondPath}", "invalid_probe",
	)
	return r.Replace(p)
}

func substituteSafeValue(k, v string, ep *Endpoint, cfg RunnerConfig) string {
	lowV := strings.ToLower(strings.TrimSpace(v))
	if lowV == "" || lowV == "xxx" || lowV == "xxxx" || strings.Contains(lowV, "<") {
		if def := defaultParamValue(k, ep, cfg); def != "" {
			return def
		}
	}
	return v
}

func defaultParamValue(name string, ep *Endpoint, cfg RunnerConfig) string {
	switch strings.ToLower(name) {
	case "mid", "vmid", "uid", "up_mid":
		if strings.Contains(ep.Title, "自己") || strings.Contains(ep.Path, "/my") || strings.Contains(ep.DocFile, "history") || strings.Contains(ep.DocFile, "fav") {
			if cfg.DedeUserID != "" {
				return cfg.DedeUserID
			}
		}
		return "2"
	case "aid", "avid":
		return "85440373"
	case "bvid":
		return "BV117411r7R1"
	case "cid":
		return "146044693"
	case "room_id", "roomid":
		return "21452505"
	case "season_id":
		return "28615"
	case "ep_id", "epid":
		if ep.Module == "manga" {
			return "329893"
		}
		return "285151"
	case "comic_id", "comicid", "mcid":
		return "26731"
	case "cvid", "id":
		if ep.Module == "article" {
			return "4139175"
		}
		return "1"
	case "keyword", "term":
		return "bilibili"
	case "type":
		return "1"
	case "oid":
		if ep.Module == "danmaku" {
			return "146044693"
		}
		return "85440373"
	case "segment_index":
		return "1"
	case "month":
		return "2024-01"
	case "date":
		return "2024-01-01"
	case "formula":
		return "E=mc^2"
	case "fnval":
		return "16"
	case "pagenum", "page_num":
		return "1"
	case "pagesize", "page_size":
		return "20"
	case "pn":
		return "1"
	case "ps":
		return "20"
	case "qn":
		return "64"
	case "platform":
		return "web"
	case "mobi_app":
		return "web"
	default:
		return ""
	}
}

func buildDefaultJSONBody(ep *Endpoint, cfg RunnerConfig) string {
	m := make(map[string]any)
	for _, bp := range ep.BodyParams {
		if !bp.Required {
			continue
		}
		def := defaultParamValue(bp.Name, ep, cfg)
		if def == "" {
			continue
		}
		sn := mapDocTypeToSchema(bp.Type)
		if sn.Type == "integer" {
			m[bp.Name] = parseIntDefault(def, 1)
		} else if sn.Type == "boolean" {
			m[bp.Name] = true
		} else {
			m[bp.Name] = def
		}
	}
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func execAndClassify(client *http.Client, req *http.Request, ep *Endpoint, res *TestResult, isDryProbe bool) {
	resp, err := client.Do(req)
	if err != nil {
		res.Category = "network_error"
		res.Error = err.Error()
		return
	}
	defer resp.Body.Close()

	res.HTTPStatus = resp.StatusCode
	res.ContentType = resp.Header.Get("Content-Type")
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		res.Category = "network_error"
		res.Error = err.Error()
		return
	}

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		res.Category = "dead_or_404"
		return
	}

	// Non-JSON valid responses (XML, protobuf, binary, image, HTML)
	ctLow := strings.ToLower(res.ContentType)
	trimmed := bytes.TrimSpace(bodyBytes)
	if len(trimmed) > 0 && trimmed[0] != '{' && trimmed[0] != '[' {
		if resp.StatusCode >= 200 && resp.StatusCode < 400 && (strings.Contains(ctLow, "xml") || strings.Contains(ctLow, "protobuf") || strings.Contains(ctLow, "octet-stream") || strings.Contains(ctLow, "image") || strings.Contains(ctLow, "text/plain") || strings.Contains(ctLow, "text/html")) {
			if isDryProbe {
				res.Category = "dry_probe_alive"
			} else {
				res.Category = "passed"
				res.HasData = true
			}
			return
		}
	}

	var parsed map[string]any
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		if isDryProbe && resp.StatusCode < 500 {
			res.Category = "dry_probe_alive"
			return
		}
		res.Category = "network_error"
		res.Error = "non-JSON response: HTTP " + fmt.Sprint(resp.StatusCode)
		return
	}

	// Extract code/message cleanly
	if cVal, ok := parsed["code"]; ok {
		if cf, ok := cVal.(float64); ok {
			ci := int(cf)
			res.BiliCode = &ci
		}
	}
	if mVal, ok := parsed["message"].(string); ok {
		res.BiliMessage = mVal
	} else if mVal, ok := parsed["msg"].(string); ok {
		res.BiliMessage = mVal
	}

	// Record sanitized top-level/data keys (no values!)
	if dataMap, ok := parsed["data"].(map[string]any); ok {
		res.HasData = len(dataMap) > 0
		for k := range dataMap {
			res.ObservedKeys = append(res.ObservedKeys, k)
		}
		sort.Strings(res.ObservedKeys)
		// Detect v_voucher risk response
		if _, hasVoucher := dataMap["v_voucher"]; hasVoucher {
			res.Category = "login_or_risk"
			res.BiliMessage = "v_voucher risk challenge"
			return
		}
	} else if dataArr, ok := parsed["data"].([]any); ok {
		res.HasData = len(dataArr) > 0
	} else if resMap, ok := parsed["result"].(map[string]any); ok {
		res.HasData = len(resMap) > 0
	}

	if isDryProbe {
		if resp.StatusCode == 404 || resp.StatusCode == 410 {
			res.Category = "dead_or_404"
		} else {
			res.Category = "dry_probe_alive"
		}
		return
	}

	if res.BiliCode != nil {
		c := *res.BiliCode
		switch {
		case c == 0:
			res.Category = "passed"
		case c == 25005 || c == 25018 || c == 41010 || c == 41021 || c == 1000004 || c == 202:
			res.Category = "role_gated"
		case c == -101 && ep.RequireApp:
			res.Category = "app_auth_required"
		case c == -101 || c == -111 || c == -352 || c == -403 || c == -412:
			if ep.RequireApp {
				res.Category = "app_auth_required"
			} else {
				res.Category = "login_or_risk"
			}
		case c == -404:
			res.Category = "stale_or_param"
		case c == -400 || c == -3 || c == 62002 || c == 62004 || c == 62012 || c == 10003:
			res.Category = "stale_or_param"
		default:
			if ep.RequireApp {
				res.Category = "app_auth_required"
			} else {
				res.Category = "stale_or_param"
			}
		}
		return
	}

	// Some APIs return {"status": true, ...} or raw JSON object without code
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		res.Category = "passed"
		res.HasData = len(parsed) > 0
		return
	}
	res.Category = "stale_or_param"
}

func fetchOwnArchiveID(client *http.Client, cookie string) string {
	req, err := http.NewRequest(http.MethodGet, "https://member.bilibili.com/x/web/archives?status=pubed&pn=1&ps=1", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Cookie", cookie)
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ""
	}
	var out struct {
		Code int `json:"code"`
		Data struct {
			ArcAudits []struct {
				Archive struct {
					Aid int64 `json:"aid"`
				} `json:"Archive"`
			} `json:"arc_audits"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &out) == nil && out.Code == 0 && len(out.Data.ArcAudits) > 0 && out.Data.ArcAudits[0].Archive.Aid > 0 {
		return fmt.Sprintf("%d", out.Data.ArcAudits[0].Archive.Aid)
	}
	return ""
}

func redactSecrets(s, dedeUserID, ownArchiveID string) string {
	if dedeUserID != "" {
		s = strings.ReplaceAll(s, dedeUserID, "<SELF_MID>")
	}
	if ownArchiveID != "" {
		s = strings.ReplaceAll(s, ownArchiveID, "<SELF_AID>")
	}
	return s
}
