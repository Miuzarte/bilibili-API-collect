package main

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var mixinKeyEncTab = [64]int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35,
	27, 43, 5, 49, 33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13,
	37, 48, 7, 16, 24, 55, 40, 61, 26, 17, 0, 1, 60, 51, 30, 4,
	22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11, 36, 20, 34, 44, 52,
}

// WbiSigner holds live WBI keys fetched from /x/web-interface/nav.
type WbiSigner struct {
	ImgKey   string
	SubKey   string
	MixinKey string
}

// GenMixinKey builds the 32-char WBI mixin_key from imgKey and subKey.
func GenMixinKey(imgKey, subKey string) string {
	orig := imgKey + subKey
	if len(orig) < 64 {
		return ""
	}
	var b strings.Builder
	b.Grow(32)
	for i := 0; i < 32; i++ {
		idx := mixinKeyEncTab[i]
		if idx < len(orig) {
			b.WriteByte(orig[idx])
		}
	}
	return b.String()
}

// FetchWbiKeys retrieves img_key and sub_key from /x/web-interface/nav.
func FetchWbiKeys(client *http.Client, cookie string) (*WbiSigner, error) {
	req, err := http.NewRequest(http.MethodGet, "https://api.bilibili.com/x/web-interface/nav", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Referer", "https://www.bilibili.com/")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var nav struct {
		Code int `json:"code"`
		Data struct {
			WbiImg struct {
				ImgURL string `json:"img_url"`
				SubURL string `json:"sub_url"`
			} `json:"wbi_img"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &nav); err != nil {
		return nil, err
	}
	imgKey := extractWbiKey(nav.Data.WbiImg.ImgURL)
	subKey := extractWbiKey(nav.Data.WbiImg.SubURL)
	if imgKey == "" || subKey == "" {
		return nil, fmt.Errorf("missing wbi_img keys in nav response (code=%d)", nav.Code)
	}
	return &WbiSigner{
		ImgKey:   imgKey,
		SubKey:   subKey,
		MixinKey: GenMixinKey(imgKey, subKey),
	}, nil
}

func extractWbiKey(u string) string {
	if u == "" {
		return ""
	}
	if idx := strings.LastIndex(u, "/"); idx >= 0 {
		u = u[idx+1:]
	}
	if dot := strings.Index(u, "."); dot >= 0 {
		u = u[:dot]
	}
	return u
}

// SignParamsAt signs params with WBI at a specific Unix timestamp (seconds).
func (w *WbiSigner) SignParamsAt(params map[string]string, wts int64) map[string]string {
	out := make(map[string]string, len(params)+2)
	for k, v := range params {
		if k == "w_rid" || k == "wts" {
			continue
		}
		out[k] = stripWbiChars(v)
	}
	out["wts"] = strconv.FormatInt(wts, 10)

	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var q strings.Builder
	for i, k := range keys {
		if i > 0 {
			q.WriteByte('&')
		}
		q.WriteString(encodeURIComponentUpper(k))
		q.WriteByte('=')
		q.WriteString(encodeURIComponentUpper(out[k]))
	}
	sum := md5.Sum([]byte(q.String() + w.MixinKey))
	out["w_rid"] = hex.EncodeToString(sum[:])
	return out
}

// SignParams signs params using the current timestamp.
func (w *WbiSigner) SignParams(params map[string]string) map[string]string {
	return w.SignParamsAt(params, time.Now().Unix())
}

func stripWbiChars(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '!', '\'', '(', ')', '*':
			continue
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// encodeURIComponentUpper encodes using %20 for spaces and uppercase hex, matching Bilibili WBI requirements.
func encodeURIComponentUpper(s string) string {
	esc := url.QueryEscape(s)
	esc = strings.ReplaceAll(esc, "+", "%20")
	return esc
}

// AppSign signs parameters using Bilibili APP MD5 signature (docs/misc/sign/APP.md).
func AppSign(params map[string]string, appKey, appSec string) map[string]string {
	if appKey == "" {
		appKey = "1d8b6e7d45233436"
		appSec = "560c52ccd288fed045859ed18bffd973"
	}
	out := make(map[string]string, len(params)+2)
	for k, v := range params {
		if k == "sign" {
			continue
		}
		out[k] = v
	}
	out["appkey"] = appKey

	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var q strings.Builder
	for i, k := range keys {
		if i > 0 {
			q.WriteByte('&')
		}
		q.WriteString(url.QueryEscape(k))
		q.WriteByte('=')
		q.WriteString(url.QueryEscape(out[k]))
	}
	sum := md5.Sum([]byte(q.String() + appSec))
	out["sign"] = hex.EncodeToString(sum[:])
	return out
}
