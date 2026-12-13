package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

var (
	reHeading        = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	reBlockquote     = regexp.MustCompile(`^>\s*(.+)$`)
	reHTTPURL        = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'*+,;=%{}]+`)
	reCorrespondHex  = regexp.MustCompile(`/correspond/1/[0-9a-fA-F]{32,}`)
	reMethodLine     = regexp.MustCompile(`请求[方式方法]+\s*[:：]\s*([A-Za-z/\s或]+)`)
	reCodeFence    = regexp.MustCompile("^```([a-zA-Z0-9_-]*)")
	rePathTemplate = regexp.MustCompile(`\{([a-zA-Z0-9_]+)\}`)
	reBacktickName = regexp.MustCompile("`([^`]+)`")
)

// ParseAllDocs walks docsDir and parses all Markdown documentation into Endpoints.
func ParseAllDocs(docsDir string) ([]*Endpoint, error) {
	var files []string
	err := filepath.WalkDir(docsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)

	var all []*Endpoint
	seenOps := make(map[string]int)

	for _, f := range files {
		eps, err := parseDocFile(docsDir, f)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f, err)
		}
		for _, ep := range eps {
			baseID := buildBaseOperationID(ep)
			if cnt, exists := seenOps[baseID]; exists {
				seenOps[baseID] = cnt + 1
				ep.ID = fmt.Sprintf("%s_%d", baseID, cnt+1)
			} else {
				seenOps[baseID] = 1
				ep.ID = baseID
			}
			all = append(all, ep)
		}
	}
	return all, nil
}

type docSection struct {
	headings       [7]string
	level          int
	lines          []string
	blockquoteURLs []blockquoteEntry
}

type blockquoteEntry struct {
	rawLine    string
	url        string
	deprecated bool
	note       string
}

func parseDocFile(docsDir, filePath string) ([]*Endpoint, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(docsDir, filePath)
	if err != nil {
		rel = filepath.Base(filePath)
	}
	relSlash := filepath.ToSlash(rel)
	docFile := "docs/" + relSlash
	parts := strings.Split(relSlash, "/")
	module := parts[0]

	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")

	var sections []*docSection
	var currentHeadings [7]string
	var cur *docSection
	inCodeBlock := false

	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			inCodeBlock = !inCodeBlock
			if cur != nil {
				cur.lines = append(cur.lines, line)
			}
			continue
		}
		if !inCodeBlock {
			if m := reHeading.FindStringSubmatch(line); m != nil {
				lvl := len(m[1])
				title := cleanHeadingTitle(m[2])
				currentHeadings[lvl] = title
				for i := lvl + 1; i <= 6; i++ {
					currentHeadings[i] = ""
				}
				// Start a new section candidate
				sec := &docSection{
					headings: currentHeadings,
					level:    lvl,
				}
				sections = append(sections, sec)
				cur = sec
				continue
			}
		}
		if cur == nil {
			cur = &docSection{}
			sections = append(sections, cur)
		}
		cur.lines = append(cur.lines, line)
		if !inCodeBlock {
			if bq := parseBlockquoteURL(line); bq != nil {
				cur.blockquoteURLs = append(cur.blockquoteURLs, *bq)
			}
		}
	}

	var endpoints []*Endpoint
	fileDeprecated := module == "album" || strings.Contains(string(raw), "本页接口均已失效")

	for _, sec := range sections {
		if len(sec.blockquoteURLs) == 0 {
			continue
		}
		// Deduplicate exact same URL within the same section (unless distinct)
		uniqueBQs := deduplicateBlockquotes(sec.blockquoteURLs)
		parsedMeta := parseSectionContent(sec.lines)

		methods := parsedMeta.methods
		if len(methods) == 0 {
			methods = inferMethods(parsedMeta)
		}

		for idx, bq := range uniqueBQs {
			u, err := url.Parse(bq.url)
			if err != nil || u.Host == "" {
				continue
			}
			cleanPath := u.Path
			if cleanPath == "" {
				cleanPath = "/"
			}
			inlineQuery := make(map[string]string)
			for k, vals := range u.Query() {
				if len(vals) > 0 {
					inlineQuery[k] = vals[0]
				}
			}

			for _, method := range methods {
				ep := &Endpoint{
					Module:          module,
					DocFile:         docFile,
					Title:           buildSectionTitle(sec.headings, idx, len(uniqueBQs), cleanPath),
					Summary:         buildSectionSummary(sec.headings),
					Description:     buildSectionDescription(docFile, sec.headings, bq.note, parsedMeta),
					RawURL:          bq.url,
					Scheme:          u.Scheme,
					Host:            u.Host,
					Path:            cleanPath,
					Method:          method,
					Deprecated:      fileDeprecated || bq.deprecated || parsedMeta.deprecated || isDeprecatedHeading(sec.headings),
					AuthNotes:       append([]string(nil), parsedMeta.authNotes...),
					RequireCookie:   parsedMeta.requireCookie,
					RequireCSRF:     parsedMeta.requireCSRF,
					RequireApp:      parsedMeta.requireApp,
					RequireWbi:      parsedMeta.requireWbi || strings.Contains(cleanPath, "/wbi/"),
					RefererNote:     parsedMeta.refererNote,
					InlineQuery:     inlineQuery,
					ResponseFormat:  parsedMeta.responseFormat,
					ResponseTables:  parsedMeta.responseTables,
					ResponseExample: parsedMeta.responseExample,
					CurlExamples:    parsedMeta.curlExamples,
					Anchor:          slugifyHeading(buildSectionSummary(sec.headings)),
				}

				if bq.note != "" && strings.Contains(strings.ToLower(bq.note), "referer") && ep.RefererNote == "" {
					ep.RefererNote = bq.note
				}

				// Path template params
				for _, pm := range rePathTemplate.FindAllStringSubmatch(cleanPath, -1) {
					ep.PathParams = append(ep.PathParams, ParamSpec{
						Name:        pm[1],
						Type:        "string",
						Required:    true,
						Description: "路径参数 " + pm[1],
						Location:    "path",
					})
				}

				// Merge inline query params if not already in QueryParams
				ep.QueryParams = append([]ParamSpec(nil), parsedMeta.queryParams...)
				for k, v := range inlineQuery {
					if !hasParam(ep.QueryParams, k) {
						ep.QueryParams = append(ep.QueryParams, ParamSpec{
							Name:        k,
							Type:        "string",
							Required:    true,
							Description: "URL 查询参数（来自接口示例）",
							Example:     v,
							Location:    "query",
						})
					}
				}
				ep.HeaderParams = append([]ParamSpec(nil), parsedMeta.headerParams...)
				ep.CookieParams = append([]ParamSpec(nil), parsedMeta.cookieParams...)
				ep.BodyType = parsedMeta.bodyType
				ep.BodyParams = append([]ParamSpec(nil), parsedMeta.bodyParams...)

				// If GET/POST dual method and params were put only in query or body, keep appropriately
				if method == "POST" && len(ep.BodyParams) == 0 && len(parsedMeta.genericParams) > 0 {
					ep.BodyParams = append([]ParamSpec(nil), parsedMeta.genericParams...)
					if ep.BodyType == "" {
						ep.BodyType = "application/x-www-form-urlencoded"
					}
				} else if method == "GET" && len(ep.QueryParams) == 0 && len(parsedMeta.genericParams) > 0 {
					ep.QueryParams = append([]ParamSpec(nil), parsedMeta.genericParams...)
				}

				// Detect WBI / CSRF from parameter names too
				for _, p := range ep.QueryParams {
					if p.Name == "w_rid" || p.Name == "wts" {
						ep.RequireWbi = true
					}
					if p.Name == "appkey" || p.Name == "access_key" {
						ep.RequireApp = true
					}
				}
				for _, p := range ep.BodyParams {
					if p.Name == "csrf" || p.Name == "csrf_token" {
						ep.RequireCSRF = true
					}
					if p.Name == "appkey" || p.Name == "access_key" {
						ep.RequireApp = true
					}
				}

				ep.ResponseSchema = buildResponseSchema(ep)
				endpoints = append(endpoints, ep)
			}
		}
	}

	return endpoints, nil
}

func parseBlockquoteURL(line string) *blockquoteEntry {
	m := reBlockquote.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return nil
	}
	body := strings.TrimSpace(m[1])
	if !strings.Contains(body, "http://") && !strings.Contains(body, "https://") {
		return nil
	}
	deprecated := strings.Contains(body, "~~") ||
		strings.Contains(body, "已失效") ||
		strings.Contains(body, "已废弃") ||
		strings.Contains(body, "已下线") ||
		strings.Contains(body, "旧接口") ||
		strings.Contains(body, "旧链接") ||
		strings.Contains(body, "（旧") ||
		strings.Contains(body, "(旧")

	// Clean strikethrough/brackets before matching URL
	cleaned := strings.ReplaceAll(body, "~~", " ")
	cleaned = strings.ReplaceAll(cleaned, "<", "")
	cleaned = strings.ReplaceAll(cleaned, ">", " ")
	u := reHTTPURL.FindString(cleaned)
	if u == "" {
		return nil
	}
	// Strip trailing punctuation like comma/period/Chinese parens
	u = strings.TrimRight(u, ".,;~`")
	// Skip concrete hex example URLs for /correspond/1/{correspondPath}
	if reCorrespondHex.MatchString(u) {
		return nil
	}
	// Note after URL
	idx := strings.Index(cleaned, u)
	note := ""
	if idx >= 0 {
		note = strings.TrimSpace(cleaned[idx+len(u):])
	}
	return &blockquoteEntry{
		rawLine:    line,
		url:        u,
		deprecated: deprecated,
		note:       note,
	}
}

func deduplicateBlockquotes(bqs []blockquoteEntry) []blockquoteEntry {
	seen := make(map[string]bool)
	var out []blockquoteEntry
	for _, bq := range bqs {
		if seen[bq.url] {
			continue
		}
		seen[bq.url] = true
		out = append(out, bq)
	}
	return out
}

type sectionMeta struct {
	methods         []string
	deprecated      bool
	authNotes       []string
	requireCookie   bool
	requireCSRF     bool
	requireApp      bool
	requireWbi      bool
	refererNote     string
	queryParams     []ParamSpec
	headerParams    []ParamSpec
	cookieParams    []ParamSpec
	bodyType        string
	bodyParams      []ParamSpec
	genericParams   []ParamSpec
	responseFormat  string
	responseTables  map[string]*TableGroup
	responseExample string
	curlExamples    []CurlExample
	notes           []string
}

func parseSectionContent(lines []string) *sectionMeta {
	meta := &sectionMeta{
		responseTables: make(map[string]*TableGroup),
	}

	inCodeBlock := false
	codeLang := ""
	var codeBuf []string
	inDetails := false
	var lastContext string
	var prevNonEmpty string

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trim := strings.TrimSpace(line)

		if strings.HasPrefix(trim, "<details") {
			inDetails = true
		} else if strings.HasPrefix(trim, "</details") {
			inDetails = false
		} else if strings.HasPrefix(trim, "<summary") {
			if strings.Contains(trim, "已失效") || strings.Contains(trim, "已弃用") || strings.Contains(trim, "已废弃") || strings.Contains(trim, "已下线") || strings.Contains(trim, "旧版API") {
				meta.deprecated = true
			}
		}

		if m := reCodeFence.FindStringSubmatch(trim); m != nil && strings.HasPrefix(trim, "```") {
			if !inCodeBlock {
				inCodeBlock = true
				codeLang = strings.ToLower(m[1])
				codeBuf = nil
			} else {
				inCodeBlock = false
				codeText := strings.Join(codeBuf, "\n")
				if codeLang == "shell" || codeLang == "bash" || codeLang == "sh" || (codeLang == "" && strings.Contains(codeText, "curl ")) {
					if curls := parseCurlBlock(codeText); len(curls) > 0 {
						meta.curlExamples = append(meta.curlExamples, curls...)
					}
				} else if (codeLang == "json" || codeLang == "jsonc" || codeLang == "") && (inDetails || strings.Contains(prevNonEmpty, "示例") || strings.Contains(prevNonEmpty, "返回")) {
					if meta.responseExample == "" && strings.HasPrefix(strings.TrimSpace(codeText), "{") {
						meta.responseExample = sanitizeExampleJSON(codeText)
					}
				}
				codeLang = ""
				codeBuf = nil
			}
			continue
		}

		if inCodeBlock {
			codeBuf = append(codeBuf, line)
			continue
		}

		// Method line
		if mm := reMethodLine.FindStringSubmatch(trim); mm != nil {
			ms := parseMethodTokens(mm[1])
			if len(ms) > 0 {
				meta.methods = ms
			}
		}

		// Auth / Sign / Referer notes
		if strings.Contains(trim, "认证方式") || strings.Contains(trim, "鉴权方式") || strings.Contains(trim, "Cookie") || strings.Contains(trim, "Wbi") || strings.Contains(trim, "WBI") || strings.Contains(trim, "APP") {
			if strings.Contains(trim, "认证方式") || strings.Contains(trim, "鉴权方式") {
				meta.authNotes = append(meta.authNotes, strings.TrimSpace(strings.Trim(trim, "*_")))
			}
			low := strings.ToLower(trim)
			if strings.Contains(low, "sessdata") || strings.Contains(low, "cookie") {
				meta.requireCookie = true
			}
			if strings.Contains(low, "csrf") || strings.Contains(low, "bili_jct") {
				meta.requireCSRF = true
			}
			if strings.Contains(low, "wbi") {
				meta.requireWbi = true
			}
			if strings.Contains(trim, "APP") && (strings.Contains(trim, "认证") || strings.Contains(trim, "鉴权") || strings.Contains(trim, "appkey") || strings.Contains(trim, "access_key")) {
				meta.requireApp = true
			}
		}
		if strings.Contains(strings.ToLower(trim), "referer") {
			meta.refererNote = trim
		}

		// Response format hints
		lowTrim := strings.ToLower(trim)
		if strings.Contains(lowTrim, "json回复") || strings.Contains(lowTrim, "json 回复") {
			meta.responseFormat = "JSON"
		} else if strings.Contains(lowTrim, "xml回复") || strings.Contains(lowTrim, "xml 回复") {
			meta.responseFormat = "XML"
		} else if strings.Contains(lowTrim, "svg回复") || strings.Contains(lowTrim, "svg 回复") {
			meta.responseFormat = "SVG"
		} else if strings.Contains(lowTrim, "protobuf") {
			meta.responseFormat = "ProtoBuf"
		}

		// Markdown Table detection
		if strings.HasPrefix(trim, "|") && i+1 < len(lines) && isTableSeparator(strings.TrimSpace(lines[i+1])) {
			headers := splitTableRow(trim)
			var rows [][]string
			j := i + 2
			for j < len(lines) {
				rTrim := strings.TrimSpace(lines[j])
				if !strings.HasPrefix(rTrim, "|") {
					break
				}
				rows = append(rows, splitTableRow(rTrim))
				j++
			}
			classifyAndStoreTable(meta, lastContext, prevNonEmpty, headers, rows)
			i = j - 1
			continue
		}

		if trim != "" && !strings.HasPrefix(trim, ">") && !strings.HasPrefix(trim, "<") {
			prevNonEmpty = trim
			if isContextHeaderLine(trim) {
				lastContext = trim
			}
		}
	}

	return meta
}

func isContextHeaderLine(trim string) bool {
	low := strings.ToLower(trim)
	return strings.Contains(low, "参数") ||
		strings.Contains(low, "对象") ||
		strings.Contains(low, "数组") ||
		strings.Contains(low, "回复") ||
		strings.Contains(low, "示例") ||
		strings.Contains(low, "列表")
}

func isTableSeparator(line string) bool {
	if !strings.HasPrefix(line, "|") {
		return false
	}
	cells := splitTableRow(line)
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		c = strings.TrimSpace(c)
		c = strings.Trim(c, ":- ")
		if c != "" {
			return false
		}
	}
	return true
}

func splitTableRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	line = strings.TrimSuffix(line, "|")
	rawCells := strings.Split(line, "|")
	cells := make([]string, len(rawCells))
	for i, c := range rawCells {
		cells[i] = strings.TrimSpace(c)
	}
	return cells
}

func classifyAndStoreTable(meta *sectionMeta, lastCtx, prevLine string, headers []string, rows [][]string) {
	if len(headers) < 2 || len(rows) == 0 {
		return
	}
	h0 := strings.ToLower(headers[0])
	ctx := strings.ToLower(prevLine)
	if ctx == "" {
		ctx = strings.ToLower(lastCtx)
	}

	// Request parameter table
	if strings.Contains(h0, "参数名") || (len(headers) >= 4 && strings.Contains(strings.ToLower(strings.Join(headers, "|")), "必要性")) {
		loc := "generic"
		bodyType := ""
		combinedCtx := strings.ToLower(lastCtx + " " + prevLine)
		switch {
		case strings.Contains(combinedCtx, "header") || strings.Contains(combinedCtx, "请求头"):
			loc = "header"
		case strings.Contains(combinedCtx, "cookie"):
			loc = "cookie"
		case strings.Contains(combinedCtx, "正文") || strings.Contains(combinedCtx, "body") || strings.Contains(combinedCtx, "json") && strings.Contains(combinedCtx, "参数") || strings.Contains(combinedCtx, "form"):
			loc = "body"
			if strings.Contains(combinedCtx, "application/json") || strings.Contains(combinedCtx, "json") {
				bodyType = "application/json"
			} else if strings.Contains(combinedCtx, "multipart/form-data") {
				bodyType = "multipart/form-data"
			} else {
				bodyType = "application/x-www-form-urlencoded"
			}
		case strings.Contains(combinedCtx, "url") || strings.Contains(combinedCtx, "query"):
			loc = "query"
		}

		for _, r := range rows {
			if len(r) < 2 {
				continue
			}
			name := cleanMarkdownText(r[0])
			if name == "" || strings.Contains(name, "…") || name == "..." {
				continue
			}
			p := ParamSpec{
				Name:     name,
				Type:     cleanMarkdownText(safeCol(r, 1)),
				Location: loc,
			}
			content := cleanMarkdownText(safeCol(r, 2))
			nec := cleanMarkdownText(safeCol(r, 3))
			remark := cleanMarkdownText(safeCol(r, 4))
			if nec != "" {
				p.Required = strings.Contains(nec, "必要") && !strings.Contains(nec, "非必要") && !strings.Contains(nec, "可选")
				p.OptionalReq = strings.Contains(nec, "可选") || strings.Contains(nec, "非必要")
			}
			descParts := []string{}
			if content != "" {
				descParts = append(descParts, content)
			}
			if nec != "" {
				descParts = append(descParts, "必要性: "+nec)
			}
			if remark != "" {
				descParts = append(descParts, remark)
			}
			p.Description = strings.Join(descParts, "；")

			switch loc {
			case "query":
				meta.queryParams = append(meta.queryParams, p)
			case "header":
				meta.headerParams = append(meta.headerParams, p)
			case "cookie":
				meta.cookieParams = append(meta.cookieParams, p)
			case "body":
				meta.bodyParams = append(meta.bodyParams, p)
				if bodyType != "" && meta.bodyType == "" {
					meta.bodyType = bodyType
				}
			default:
				meta.genericParams = append(meta.genericParams, p)
			}
		}
		return
	}

	// Response schema table
	if strings.Contains(h0, "字段") || strings.Contains(h0, "项") {
		targetName, isArray := normalizeResponseTableTarget(prevLine, lastCtx)
		if targetName == "" {
			return
		}
		tg := &TableGroup{
			Name:    targetName,
			IsArray: isArray,
		}
		for _, r := range rows {
			if len(r) < 2 {
				continue
			}
			name := cleanMarkdownText(r[0])
			if name == "" || strings.Contains(name, "…") || name == "..." {
				continue
			}
			rawType := cleanMarkdownText(safeCol(r, 1))
			tg.Fields = append(tg.Fields, TableField{
				Name:     name,
				Type:     rawType,
				Content:  cleanMarkdownText(safeCol(r, 2)),
				Remark:   cleanMarkdownText(safeCol(r, 3)),
				Nullable: strings.Contains(strings.ToLower(rawType), "null"),
			})
		}
		if len(tg.Fields) > 0 {
			meta.responseTables[targetName] = tg
		}
	}
}

func normalizeResponseTableTarget(prevLine, lastCtx string) (string, bool) {
	line := strings.TrimSpace(prevLine)
	if !strings.Contains(line, "对象") && !strings.Contains(line, "数组") && !strings.Contains(line, "根") {
		line = strings.TrimSpace(lastCtx)
	}
	if line == "" {
		return "", false
	}
	if strings.Contains(line, "根对象") || line == "根" {
		return "root", false
	}
	isArray := strings.Contains(line, "数组") && !strings.Contains(line, "数组中的对象") && !strings.Contains(line, "[] 中的对象") && !strings.Contains(line, "[]中的对象")
	// Extract backtick names e.g. `data`中的`pages`数组 中的对象
	matches := reBacktickName.FindAllStringSubmatch(line, -1)
	if len(matches) > 0 {
		last := matches[len(matches)-1][1]
		last = strings.TrimSuffix(last, "[]")
		if dot := strings.LastIndex(last, "."); dot >= 0 {
			last = last[dot+1:]
		}
		return strings.TrimSpace(last), isArray
	}
	// Fallback without backticks: e.g. "data 对象："
	cleaned := strings.NewReplacer("对象", "", "数组", "", "中的", " ", "：", "", ":", "", "*", "").Replace(line)
	fields := strings.Fields(cleaned)
	if len(fields) > 0 {
		last := strings.TrimSuffix(fields[len(fields)-1], "[]")
		if dot := strings.LastIndex(last, "."); dot >= 0 {
			last = last[dot+1:]
		}
		return last, isArray
	}
	return "", false
}

func buildResponseSchema(ep *Endpoint) *SchemaNode {
	// Non-JSON responses
	switch ep.ResponseFormat {
	case "XML":
		return &SchemaNode{Type: "string", Description: "XML 响应内容"}
	case "SVG":
		return &SchemaNode{Type: "string", Description: "SVG 矢量图形响应"}
	case "ProtoBuf":
		return &SchemaNode{Type: "string", Format: "binary", Description: "Protobuf 二进制响应"}
	}
	if strings.HasSuffix(ep.Path, ".xml") {
		return &SchemaNode{Type: "string", Description: "XML 响应内容"}
	}
	if strings.HasSuffix(ep.Path, ".bin") {
		return &SchemaNode{Type: "string", Format: "binary", Description: "二进制响应内容"}
	}

	root := &SchemaNode{
		Type:       "object",
		Properties: make(map[string]*SchemaNode),
	}

	if tg, ok := ep.ResponseTables["root"]; ok {
		visited := map[string]bool{"root": true}
		populateObjectFromTable(root, tg, ep.ResponseTables, visited, 0)
	}

	// Enrich from sanitized JSON example if root is empty or data/result is unexpanded
	if ep.ResponseExample != "" {
		var parsed any
		if err := json.Unmarshal([]byte(ep.ResponseExample), &parsed); err == nil {
			if m, ok := parsed.(map[string]any); ok {
				exNode := inferSchemaFromJSON(m, 0)
				if len(root.Properties) == 0 {
					root = exNode
				} else {
					mergeSchemaNodes(root, exNode)
				}
			}
		}
	}

	// Fallback standard Bilibili envelope if still empty
	if len(root.Properties) == 0 {
		root.Properties["code"] = &SchemaNode{Type: "integer", Description: "返回值，0 表示成功"}
		root.Properties["message"] = &SchemaNode{Type: "string", Description: "错误信息"}
		root.Properties["ttl"] = &SchemaNode{Type: "integer", Description: "1"}
		root.Properties["data"] = &SchemaNode{Type: "object", Description: "响应数据"}
		root.PropOrder = []string{"code", "message", "ttl", "data"}
	}
	return root
}

func populateObjectFromTable(node *SchemaNode, tg *TableGroup, all map[string]*TableGroup, visited map[string]bool, depth int) {
	if depth > 6 || tg == nil {
		return
	}
	if node.Properties == nil {
		node.Properties = make(map[string]*SchemaNode)
	}
	for _, f := range tg.Fields {
		if f.Name == "" {
			continue
		}
		if _, exists := node.Properties[f.Name]; exists {
			continue
		}
		prop := mapDocTypeToSchema(f.Type)
		desc := f.Content
		if f.Remark != "" {
			if desc != "" {
				desc += "；" + f.Remark
			} else {
				desc = f.Remark
			}
		}
		prop.Description = desc
		if f.Nullable {
			prop.Nullable = true
		}

		// Link nested table if present and not visited
		if childTG, ok := all[f.Name]; ok && !visited[f.Name] {
			visited[f.Name] = true
			if prop.Type == "array" || childTG.IsArray {
				prop.Type = "array"
				item := &SchemaNode{Type: "object"}
				if childTG.IsArray {
					// Check if array table describes items or has sub-object
					for _, cf := range childTG.Fields {
						if strings.Contains(cf.Type, "obj") {
							if objTG, ok2 := all[f.Name]; ok2 && !objTG.IsArray {
								populateObjectFromTable(item, objTG, all, visited, depth+1)
							}
							break
						}
					}
					if len(item.Properties) == 0 && len(childTG.Fields) > 0 {
						item = mapDocTypeToSchema(childTG.Fields[0].Type)
					}
				} else {
					populateObjectFromTable(item, childTG, all, visited, depth+1)
				}
				prop.Items = item
			} else if prop.Type == "object" || prop.Type == "" {
				prop.Type = "object"
				populateObjectFromTable(prop, childTG, all, visited, depth+1)
			}
			delete(visited, f.Name)
		}

		node.Properties[f.Name] = prop
		node.PropOrder = append(node.PropOrder, f.Name)
	}
}

func mapDocTypeToSchema(raw string) *SchemaNode {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return &SchemaNode{Type: "string"}
	}
	nullable := strings.Contains(s, "null")
	// Handle array syntax: array, list(str), number[], string[], etc.
	if strings.HasSuffix(s, "[]") {
		inner := strings.TrimSuffix(s, "[]")
		return &SchemaNode{Type: "array", Items: mapDocTypeToSchema(inner), Nullable: nullable}
	}
	if strings.HasPrefix(s, "list(") || strings.HasPrefix(s, "array(") {
		inner := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "list("), "array("), ")")
		return &SchemaNode{Type: "array", Items: mapDocTypeToSchema(inner), Nullable: nullable}
	}
	switch {
	case strings.Contains(s, "array") || strings.Contains(s, "list"):
		return &SchemaNode{Type: "array", Items: &SchemaNode{Type: "object"}, Nullable: nullable}
	case strings.Contains(s, "obj") || strings.Contains(s, "map") || strings.Contains(s, "dict"):
		return &SchemaNode{Type: "object", Nullable: nullable}
	case strings.Contains(s, "bool"):
		return &SchemaNode{Type: "boolean", Nullable: nullable}
	case strings.Contains(s, "float") || strings.Contains(s, "double") || s == "number":
		return &SchemaNode{Type: "number", Nullable: nullable}
	case strings.Contains(s, "num") || strings.Contains(s, "int") || strings.Contains(s, "long"):
		return &SchemaNode{Type: "integer", Nullable: nullable}
	case strings.Contains(s, "file") || strings.Contains(s, "binary"):
		return &SchemaNode{Type: "string", Format: "binary", Nullable: nullable}
	case strings.Contains(s, "str") || strings.Contains(s, "char"):
		return &SchemaNode{Type: "string", Nullable: nullable}
	case s == "null":
		return &SchemaNode{Type: "string", Nullable: true}
	default:
		return &SchemaNode{Type: "string", Nullable: nullable}
	}
}

func inferSchemaFromJSON(v any, depth int) *SchemaNode {
	if depth > 5 || v == nil {
		return &SchemaNode{Type: "string", Nullable: true}
	}
	switch val := v.(type) {
	case map[string]any:
		n := &SchemaNode{Type: "object", Properties: make(map[string]*SchemaNode)}
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			n.Properties[k] = inferSchemaFromJSON(val[k], depth+1)
			n.PropOrder = append(n.PropOrder, k)
		}
		return n
	case []any:
		item := &SchemaNode{Type: "object"}
		if len(val) > 0 {
			item = inferSchemaFromJSON(val[0], depth+1)
		}
		return &SchemaNode{Type: "array", Items: item}
	case bool:
		return &SchemaNode{Type: "boolean"}
	case float64:
		if val == float64(int64(val)) {
			return &SchemaNode{Type: "integer"}
		}
		return &SchemaNode{Type: "number"}
	case string:
		return &SchemaNode{Type: "string"}
	default:
		return &SchemaNode{Type: "string"}
	}
}

func mergeSchemaNodes(dst, src *SchemaNode) {
	if dst == nil || src == nil {
		return
	}
	if dst.Type == "object" && src.Type == "object" {
		if dst.Properties == nil {
			dst.Properties = make(map[string]*SchemaNode)
		}
		for _, k := range src.PropOrder {
			sp := src.Properties[k]
			if dp, ok := dst.Properties[k]; ok {
				mergeSchemaNodes(dp, sp)
			} else {
				dst.Properties[k] = sp
				dst.PropOrder = append(dst.PropOrder, k)
			}
		}
	} else if dst.Type == "array" && src.Type == "array" && dst.Items != nil && src.Items != nil {
		mergeSchemaNodes(dst.Items, src.Items)
	}
}

func parseMethodTokens(raw string) []string {
	up := strings.ToUpper(raw)
	var out []string
	seen := map[string]bool{}
	for _, tok := range []string{"GET", "POST", "PUT", "DELETE", "PATCH"} {
		if strings.Contains(up, tok) && !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	return out
}

func inferMethods(meta *sectionMeta) []string {
	if len(meta.bodyParams) > 0 {
		return []string{"POST"}
	}
	for _, c := range meta.curlExamples {
		if c.Method == "POST" || c.Method == "PUT" || c.Method == "DELETE" {
			return []string{c.Method}
		}
	}
	return []string{"GET"}
}

func parseCurlBlock(block string) []CurlExample {
	// Join line continuations
	joined := strings.ReplaceAll(block, "\\\r\n", " ")
	joined = strings.ReplaceAll(joined, "\\\n", " ")
	var out []CurlExample
	for _, line := range strings.Split(joined, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "-curl ") {
			line = strings.TrimPrefix(line, "-")
		}
		if !strings.HasPrefix(line, "curl ") && line != "curl" {
			continue
		}
		tokens := splitShellTokens(line)
		ce := parseCurlTokens(tokens)
		ce.Raw = line
		if ce.URL != "" {
			out = append(out, ce)
		}
	}
	return out
}

func splitShellTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false
	hasToken := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			hasToken = true
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			hasToken = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			hasToken = true
			continue
		}
		if unicode.IsSpace(rune(c)) && !inSingle && !inDouble {
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
			continue
		}
		cur.WriteByte(c)
		hasToken = true
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func parseCurlTokens(tokens []string) CurlExample {
	ce := CurlExample{
		Headers: make(map[string]string),
		Method:  "GET",
	}
	explicitMethod := ""
	for i := 1; i < len(tokens); i++ {
		t := tokens[i]
		next := func() string {
			if i+1 < len(tokens) {
				i++
				return tokens[i]
			}
			return ""
		}
		switch {
		case t == "-G" || t == "--get":
			ce.GetWithData = true
		case t == "-X" || t == "--request":
			explicitMethod = strings.ToUpper(next())
		case strings.HasPrefix(t, "-X") && len(t) > 2:
			explicitMethod = strings.ToUpper(t[2:])
		case t == "-H" || t == "--header":
			hdr := next()
			if k, v, ok := strings.Cut(hdr, ":"); ok {
				k = strings.TrimSpace(k)
				v = strings.TrimSpace(v)
				if strings.EqualFold(k, "Cookie") {
					ce.Cookie = v
				} else if strings.EqualFold(k, "Content-Type") {
					ce.ContentType = v
					ce.Headers[k] = v
				} else {
					ce.Headers[k] = v
				}
			}
		case t == "-b" || t == "--cookie":
			ce.Cookie = next()
		case t == "-A" || t == "--user-agent":
			ce.Headers["User-Agent"] = next()
		case t == "-e" || t == "--referer":
			ce.Headers["Referer"] = next()
		case t == "--compressed":
			// no-op
		case t == "-o" || t == "--output":
			_ = next()
		case t == "--url-query":
			val := next()
			if k, v, ok := strings.Cut(val, "="); ok {
				ce.QueryParams = append(ce.QueryParams, [2]string{k, v})
			}
		case t == "-d" || t == "--data" || t == "--data-raw" || t == "--data-binary" || t == "--data-ascii":
			val := next()
			if strings.HasPrefix(strings.TrimSpace(val), "{") || strings.HasPrefix(strings.TrimSpace(val), "[") {
				ce.RawBody = val
				ce.HasRawBody = true
			} else {
				for _, kv := range strings.Split(val, "&") {
					if k, v, ok := strings.Cut(kv, "="); ok {
						ce.FormParams = append(ce.FormParams, [2]string{k, v})
					} else if kv != "" {
						ce.RawBody = val
						ce.HasRawBody = true
					}
				}
			}
		case t == "--data-urlencode" || t == "---data-urlencode":
			val := next()
			if k, v, ok := strings.Cut(val, "="); ok {
				ce.FormParams = append(ce.FormParams, [2]string{k, v})
			}
		case t == "-F" || t == "--form":
			val := next()
			if k, v, ok := strings.Cut(val, "="); ok {
				ce.Multipart = append(ce.Multipart, [2]string{k, v})
			}
		case t == "--url":
			ce.URL = next()
		case !strings.HasPrefix(t, "-") && (strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://")):
			ce.URL = t
		}
	}

	if ce.GetWithData {
		ce.QueryParams = append(ce.QueryParams, ce.FormParams...)
		ce.FormParams = nil
		ce.Method = "GET"
	} else if explicitMethod != "" {
		ce.Method = explicitMethod
	} else if len(ce.FormParams) > 0 || len(ce.Multipart) > 0 || ce.HasRawBody {
		ce.Method = "POST"
	}
	return ce
}

func sanitizeExampleJSON(raw string) string {
	// Remove // comments outside quotes and trailing commas so JSON is valid
	var out strings.Builder
	inString := false
	escaped := false
	lines := strings.Split(raw, "\n")
	for li, line := range lines {
		inString = false
		escaped = false
		cutIdx := -1
		for i := 0; i < len(line); i++ {
			c := line[i]
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && inString {
				escaped = true
				continue
			}
			if c == '"' {
				inString = !inString
				continue
			}
			if !inString && i+1 < len(line) && line[i] == '/' && line[i+1] == '/' {
				cutIdx = i
				break
			}
		}
		if cutIdx >= 0 {
			line = strings.TrimRight(line[:cutIdx], " \t")
		}
		if strings.TrimSpace(line) == "..." {
			continue
		}
		if li > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(line)
	}
	s := out.String()
	// Strip trailing commas before } or ]
	reTrail := regexp.MustCompile(`,(\s*[}\]])`)
	s = reTrail.ReplaceAllString(s, "$1")
	var v any
	if err := json.Unmarshal([]byte(s), &v); err == nil {
		b, err := json.MarshalIndent(v, "", "  ")
		if err == nil {
			return string(b)
		}
	}
	return ""
}

func cleanHeadingTitle(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "#")
	return strings.TrimSpace(s)
}

func isDeprecatedHeading(h [7]string) bool {
	for i := 1; i <= 6; i++ {
		if strings.Contains(h[i], "已失效") || strings.Contains(h[i], "已废弃") || strings.Contains(h[i], "已下线") || strings.Contains(h[i], "已弃用") || strings.Contains(h[i], "（失效）") || strings.Contains(h[i], "(失效)") || strings.Contains(h[i], "~~") {
			return true
		}
	}
	return false
}

func buildSectionSummary(h [7]string) string {
	var parts []string
	for i := 2; i <= 6; i++ {
		if h[i] != "" {
			parts = append(parts, strings.ReplaceAll(h[i], "~~", ""))
		}
	}
	if len(parts) == 0 && h[1] != "" {
		return strings.ReplaceAll(h[1], "~~", "")
	}
	return strings.Join(parts, " - ")
}

func buildSectionTitle(h [7]string, idx, total int, path string) string {
	s := buildSectionSummary(h)
	if total > 1 {
		return fmt.Sprintf("%s (%s)", s, path)
	}
	return s
}

func buildSectionDescription(docFile string, h [7]string, bqNote string, meta *sectionMeta) string {
	var b strings.Builder
	fmt.Fprintf(&b, "来源文档: `%s`", docFile)
	if len(meta.authNotes) > 0 {
		fmt.Fprintf(&b, "\n\n%s", strings.Join(meta.authNotes, "\n"))
	}
	if meta.refererNote != "" {
		fmt.Fprintf(&b, "\n\nReferer 说明: %s", meta.refererNote)
	}
	if bqNote != "" {
		fmt.Fprintf(&b, "\n\n接口备注: %s", bqNote)
	}
	return b.String()
}

func buildBaseOperationID(ep *Endpoint) string {
	mod := sanitizeIDPart(ep.Module)
	method := strings.ToLower(ep.Method)
	pathPart := sanitizeIDPart(strings.TrimPrefix(ep.Path, "/"))
	if pathPart == "" {
		pathPart = "root"
	}
	// If host is non-default, include subdomain hint for uniqueness/clarity
	hostHint := ""
	if ep.Host != "api.bilibili.com" {
		hostHint = sanitizeIDPart(strings.Split(ep.Host, ".")[0]) + "_"
	}
	return fmt.Sprintf("%s_%s_%s%s", mod, method, hostHint, pathPart)
}

func sanitizeIDPart(s string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevUnderscore = false
		} else if !prevUnderscore {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}

func slugifyHeading(s string) string {
	return strings.TrimSpace(strings.ToLower(strings.ReplaceAll(s, " ", "-")))
}

func cleanMarkdownText(s string) string {
	s = strings.ReplaceAll(s, "<br />", "; ")
	s = strings.ReplaceAll(s, "<br/>", "; ")
	s = strings.ReplaceAll(s, "<br>", "; ")
	s = strings.ReplaceAll(s, "~~", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.TrimSpace(s)
}

func safeCol(r []string, idx int) string {
	if idx < len(r) {
		return r[idx]
	}
	return ""
}

func hasParam(list []ParamSpec, name string) bool {
	for _, p := range list {
		if p.Name == name {
			return true
		}
	}
	return false
}

func parseIntDefault(s string, def int) int {
	if v, err := strconv.Atoi(s); err == nil {
		return v
	}
	return def
}
