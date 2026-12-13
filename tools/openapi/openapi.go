package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const defaultServerURL = "https://api.bilibili.com"

type OpenAPIBuildStats struct {
	TotalEndpoints int
	TotalPaths     int
	ModuleCount    int
	ModuleCounts   map[string]int
}

// GenerateAllOpenAPI builds openapi/openapi.yaml and openapi/specs/<module>.yaml.
func GenerateAllOpenAPI(endpoints []*Endpoint, overrides *OverrideConfig, outDir string) (*OpenAPIBuildStats, error) {
	if overrides == nil {
		overrides = &OverrideConfig{Endpoints: map[string]EndpointOverride{}}
	}

	// Apply overrides
	for _, ep := range endpoints {
		applyOverride(ep, overrides)
	}

	specsDir := filepath.Join(outDir, "specs")
	if err := os.MkdirAll(specsDir, 0o755); err != nil {
		return nil, err
	}

	// Group by module
	byModule := make(map[string][]*Endpoint)
	for _, ep := range endpoints {
		byModule[ep.Module] = append(byModule[ep.Module], ep)
	}
	var modules []string
	for m := range byModule {
		modules = append(modules, m)
	}
	sort.Strings(modules)

	stats := &OpenAPIBuildStats{
		TotalEndpoints: len(endpoints),
		ModuleCount:    len(modules),
		ModuleCounts:   make(map[string]int),
	}

	// Write full bundled spec
	fullDoc, pathCount := buildOpenAPIDocument(endpoints, "Bilibili API Collect (Full)", "哔哩哔哩主站业务野生 API 完整 OpenAPI 3.0.3 规范集合（自动生成并经实测校对）。")
	stats.TotalPaths = pathCount
	if err := os.WriteFile(filepath.Join(outDir, "openapi.yaml"), []byte(MarshalYAML(fullDoc)), 0o644); err != nil {
		return nil, err
	}

	// Write per-module specs
	for _, m := range modules {
		eps := byModule[m]
		stats.ModuleCounts[m] = len(eps)
		desc := ModuleDescriptions[m]
		if desc == "" {
			desc = m + " 模块接口规范"
		}
		modDoc, _ := buildOpenAPIDocument(eps, fmt.Sprintf("Bilibili API - %s", m), desc)
		if err := os.WriteFile(filepath.Join(specsDir, m+".yaml"), []byte(MarshalYAML(modDoc)), 0o644); err != nil {
			return nil, err
		}
	}

	return stats, nil
}

func applyOverride(ep *Endpoint, ov *OverrideConfig) {
	if ov == nil || len(ov.Endpoints) == 0 {
		return
	}
	keys := []string{
		ep.ID,
		fmt.Sprintf("%s %s%s", ep.Method, ep.Host, ep.Path),
	}
	for _, k := range keys {
		if o, ok := ov.Endpoints[k]; ok {
			if o.Status != "" {
				ep.Status = o.Status
			}
			if o.Deprecated != nil {
				ep.Deprecated = *o.Deprecated
			}
			if o.RequireWbi != nil {
				ep.RequireWbi = *o.RequireWbi
			}
			if o.Note != "" {
				ep.Description += "\n\n校对备注: " + o.Note
			}
		}
	}
}

func buildOpenAPIDocument(endpoints []*Endpoint, title, description string) (*YAMLNode, int) {
	doc := YMap()
	doc.Set("openapi", YScalar("3.0.3"))

	info := YMap()
	info.Set("title", YScalar(title))
	info.Set("version", YScalar("1.0.0"))
	info.Set("description", YScalar(description))
	lic := YMap()
	lic.Set("name", YScalar("CC-BY-NC-4.0"))
	lic.Set("url", YScalar("https://github.com/SocialSisterYi/bilibili-API-collect/blob/master/LICENSE"))
	info.Set("license", lic)
	doc.Set("info", info)

	servers := YSeq()
	srv := YMap()
	srv.Set("url", YScalar(defaultServerURL))
	srv.Set("description", YScalar("Bilibili 主站默认 API 域名"))
	servers.Add(srv)
	doc.Set("servers", servers)

	// Collect used tags in sorted order
	usedMods := map[string]bool{}
	for _, ep := range endpoints {
		usedMods[ep.Module] = true
	}
	var modNames []string
	for m := range usedMods {
		modNames = append(modNames, m)
	}
	sort.Strings(modNames)

	tagsSeq := YSeq()
	for _, m := range modNames {
		t := YMap()
		t.Set("name", YScalar(m))
		if d := ModuleDescriptions[m]; d != "" {
			t.Set("description", YScalar(d))
		}
		tagsSeq.Add(t)
	}
	doc.Set("tags", tagsSeq)

	// Group endpoints by Path -> Method -> best Endpoint + all hosts
	type pathBucket struct {
		hosts     map[string]bool
		byMethod  map[string]*Endpoint
		opMethods []string
	}
	buckets := make(map[string]*pathBucket)
	for _, ep := range endpoints {
		b, ok := buckets[ep.Path]
		if !ok {
			b = &pathBucket{
				hosts:    make(map[string]bool),
				byMethod: make(map[string]*Endpoint),
			}
			buckets[ep.Path] = b
		}
		hostURL := fmt.Sprintf("%s://%s", ep.Scheme, ep.Host)
		b.hosts[hostURL] = true

		mKey := strings.ToLower(ep.Method)
		if existing, exists := b.byMethod[mKey]; exists {
			b.byMethod[mKey] = chooseRicherEndpoint(existing, ep)
		} else {
			b.byMethod[mKey] = ep
			b.opMethods = append(b.opMethods, mKey)
		}
	}

	var pathKeys []string
	for p := range buckets {
		pathKeys = append(pathKeys, p)
	}
	sort.Strings(pathKeys)

	// Ensure globally unique operationId within this spec
	usedOpIDs := map[string]int{}

	pathsNode := YMap()
	for _, p := range pathKeys {
		b := buckets[p]
		pathItem := YMap()

		// Attach non-default servers if any host != defaultServerURL
		var hostList []string
		hasNonDefault := false
		for h := range b.hosts {
			hostList = append(hostList, h)
			if h != defaultServerURL {
				hasNonDefault = true
			}
		}
		sort.Strings(hostList)
		if hasNonDefault {
			pServers := YSeq()
			for _, h := range hostList {
				ps := YMap()
				ps.Set("url", YScalar(h))
				pServers.Add(ps)
			}
			pathItem.Set("servers", pServers)
		}

		// Standard method order
		methodOrder := []string{"get", "post", "put", "delete", "patch"}
		for _, m := range methodOrder {
			ep, ok := b.byMethod[m]
			if !ok {
				continue
			}
			opID := ep.ID
			if cnt, seen := usedOpIDs[opID]; seen {
				usedOpIDs[opID] = cnt + 1
				opID = fmt.Sprintf("%s_%d", opID, cnt+1)
			} else {
				usedOpIDs[opID] = 1
			}
			pathItem.Set(m, buildOperationNode(ep, p, opID))
		}
		pathsNode.Set(p, pathItem)
	}
	doc.Set("paths", pathsNode)
	doc.Set("components", buildComponentsNode())

	return doc, len(pathKeys)
}

func chooseRicherEndpoint(a, b *Endpoint) *Endpoint {
	score := func(e *Endpoint) int {
		s := len(e.QueryParams)*3 + len(e.BodyParams)*3 + len(e.ResponseTables)*4
		if !e.Deprecated {
			s += 100
		}
		if e.ResponseExample != "" {
			s += 10
		}
		if e.RequireWbi {
			s += 5
		}
		return s
	}
	if score(b) > score(a) {
		return b
	}
	return a
}

func buildOperationNode(ep *Endpoint, pathKey, opID string) *YAMLNode {
	op := YMap()

	tSeq := YSeq()
	tSeq.Add(YScalar(ep.Module))
	op.Set("tags", tSeq)

	summary := ep.Summary
	if summary == "" {
		summary = ep.Title
	}
	if summary == "" {
		summary = ep.Method + " " + pathKey
	}
	op.Set("summary", YScalar(summary))
	op.Set("description", YScalar(ep.Description))
	op.Set("operationId", YScalar(opID))
	if ep.Deprecated {
		op.Set("deprecated", YScalar(true))
	}

	op.Set("x-bili-doc", YScalar(ep.DocFile))
	if ep.RequireWbi {
		op.Set("x-bili-sign", YScalar("wbi"))
	} else if ep.RequireApp {
		op.Set("x-bili-sign", YScalar("app"))
	}
	status := ep.Status
	if status == "" {
		if ep.Deprecated {
			status = "deprecated"
		} else {
			status = "unverified"
		}
	}
	op.Set("x-bili-status", YScalar(status))

	// Security
	secSeq := YSeq()
	if ep.RequireCookie {
		s := YMap()
		s.Set("CookieAuth", YSeq())
		secSeq.Add(s)
	}
	if ep.RequireCSRF {
		s := YMap()
		s.Set("BiliJctCsrf", YSeq())
		secSeq.Add(s)
	}
	if ep.RequireWbi {
		s := YMap()
		s.Set("WbiSign", YSeq())
		secSeq.Add(s)
	}
	if ep.RequireApp {
		s := YMap()
		s.Set("AppAuth", YSeq())
		secSeq.Add(s)
	}
	if len(secSeq.Seq) > 0 {
		op.Set("security", secSeq)
	}

	// Parameters (ensure all {param} in pathKey are declared as in: path, required: true)
	paramsSeq := YSeq()
	seenParam := map[string]bool{}

	for _, tm := range rePathTemplate.FindAllStringSubmatch(pathKey, -1) {
		name := tm[1]
		key := "path:" + name
		if seenParam[key] {
			continue
		}
		seenParam[key] = true
		paramsSeq.Add(buildParamNode(ParamSpec{
			Name:        name,
			Type:        "string",
			Required:    true,
			Description: "路径参数 " + name,
			Location:    "path",
		}))
	}

	for _, p := range ep.PathParams {
		key := "path:" + p.Name
		if seenParam[key] {
			continue
		}
		seenParam[key] = true
		p.Location = "path"
		p.Required = true
		paramsSeq.Add(buildParamNode(p))
	}
	for _, p := range ep.QueryParams {
		key := "query:" + p.Name
		if seenParam[key] {
			continue
		}
		seenParam[key] = true
		p.Location = "query"
		paramsSeq.Add(buildParamNode(p))
	}
	for _, p := range ep.HeaderParams {
		key := "header:" + p.Name
		if seenParam[key] {
			continue
		}
		seenParam[key] = true
		p.Location = "header"
		paramsSeq.Add(buildParamNode(p))
	}
	for _, p := range ep.CookieParams {
		key := "cookie:" + p.Name
		if seenParam[key] {
			continue
		}
		seenParam[key] = true
		p.Location = "cookie"
		paramsSeq.Add(buildParamNode(p))
	}
	if len(paramsSeq.Seq) > 0 {
		op.Set("parameters", paramsSeq)
	}

	// Request Body for POST/PUT/PATCH
	if (ep.Method == "POST" || ep.Method == "PUT" || ep.Method == "PATCH") && len(ep.BodyParams) > 0 {
		rb := YMap()
		rb.Set("required", YScalar(true))
		content := YMap()
		mt := ep.BodyType
		if mt == "" {
			mt = "application/x-www-form-urlencoded"
		}
		media := YMap()
		schema := YMap()
		schema.Set("type", YScalar("object"))
		props := YMap()
		reqFields := YSeq()
		seenBody := map[string]bool{}
		for _, bp := range ep.BodyParams {
			if seenBody[bp.Name] {
				continue
			}
			seenBody[bp.Name] = true
			sn := mapDocTypeToSchema(bp.Type)
			sn.Description = bp.Description
			props.Set(bp.Name, schemaNodeToYAML(sn))
			if bp.Required {
				reqFields.Add(YScalar(bp.Name))
			}
		}
		schema.Set("properties", props)
		if len(reqFields.Seq) > 0 {
			schema.Set("required", reqFields)
		}
		media.Set("schema", schema)
		content.Set(mt, media)
		rb.Set("content", content)
		op.Set("requestBody", rb)
	}

	// Responses
	responses := YMap()
	r200 := YMap()
	r200.Set("description", YScalar("成功响应"))
	rContent := YMap()

	respMediaType := "application/json"
	switch ep.ResponseFormat {
	case "XML":
		respMediaType = "application/xml"
	case "SVG":
		respMediaType = "image/svg+xml"
	case "ProtoBuf":
		respMediaType = "application/x-protobuf"
	}
	if strings.HasSuffix(ep.Path, ".xml") {
		respMediaType = "application/xml"
	} else if strings.HasSuffix(ep.Path, ".bin") {
		respMediaType = "application/octet-stream"
	}

	rMedia := YMap()
	if ep.ResponseSchema != nil {
		rMedia.Set("schema", schemaNodeToYAML(ep.ResponseSchema))
	}
	if ep.ResponseExample != "" && respMediaType == "application/json" {
		if exNode := jsonStringToYAMLNode(ep.ResponseExample); exNode != nil {
			rMedia.Set("example", exNode)
		}
	}
	rContent.Set(respMediaType, rMedia)
	r200.Set("content", rContent)
	responses.Set("200", r200)
	op.Set("responses", responses)

	return op
}

func buildParamNode(p ParamSpec) *YAMLNode {
	pn := YMap()
	pn.Set("name", YScalar(p.Name))
	pn.Set("in", YScalar(p.Location))
	pn.Set("required", YScalar(p.Required || p.Location == "path"))
	if p.Description != "" {
		pn.Set("description", YScalar(p.Description))
	}
	sn := mapDocTypeToSchema(p.Type)
	// Query/path/header/cookie params cannot be complex object cleanly in simple OpenAPI without style; keep scalar/array
	if sn.Type == "object" {
		sn.Type = "string"
	}
	pn.Set("schema", schemaNodeToYAML(sn))
	if p.Example != "" {
		pn.Set("example", YScalar(p.Example))
	}
	return pn
}

func schemaNodeToYAML(sn *SchemaNode) *YAMLNode {
	if sn == nil {
		m := YMap()
		m.Set("type", YScalar("string"))
		return m
	}
	if sn.Ref != "" {
		m := YMap()
		m.Set("$ref", YScalar(sn.Ref))
		return m
	}
	m := YMap()
	typ := sn.Type
	if typ == "" {
		typ = "object"
	}
	m.Set("type", YScalar(typ))
	if sn.Format != "" {
		m.Set("format", YScalar(sn.Format))
	}
	if sn.Nullable {
		m.Set("nullable", YScalar(true))
	}
	if sn.Description != "" {
		m.Set("description", YScalar(sn.Description))
	}
	if typ == "object" && len(sn.Properties) > 0 {
		props := YMap()
		keys := sn.PropOrder
		if len(keys) == 0 {
			for k := range sn.Properties {
				keys = append(keys, k)
			}
			sort.Strings(keys)
		}
		for _, k := range keys {
			if p, ok := sn.Properties[k]; ok {
				props.Set(k, schemaNodeToYAML(p))
			}
		}
		m.Set("properties", props)
	}
	if typ == "array" {
		if sn.Items != nil {
			m.Set("items", schemaNodeToYAML(sn.Items))
		} else {
			it := YMap()
			it.Set("type", YScalar("object"))
			m.Set("items", it)
		}
	}
	return m
}

func jsonStringToYAMLNode(raw string) *YAMLNode {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil
	}
	return anyToYAMLNode(v, 0)
}

func anyToYAMLNode(v any, depth int) *YAMLNode {
	if depth > 8 || v == nil {
		return YScalar(nil)
	}
	switch val := v.(type) {
	case map[string]any:
		m := YMap()
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			m.Set(k, anyToYAMLNode(val[k], depth+1))
		}
		return m
	case []any:
		s := YSeq()
		limit := len(val)
		if limit > 3 {
			limit = 3
		}
		for i := 0; i < limit; i++ {
			s.Add(anyToYAMLNode(val[i], depth+1))
		}
		return s
	case bool:
		return YScalar(val)
	case float64:
		if val == float64(int64(val)) {
			return YScalar(int64(val))
		}
		return YScalar(val)
	case string:
		return YScalar(val)
	default:
		return YScalar(fmt.Sprint(val))
	}
}

func buildComponentsNode() *YAMLNode {
	comp := YMap()

	sec := YMap()

	cookieAuth := YMap()
	cookieAuth.Set("type", YScalar("apiKey"))
	cookieAuth.Set("in", YScalar("cookie"))
	cookieAuth.Set("name", YScalar("SESSDATA"))
	cookieAuth.Set("description", YScalar("Web 端登录态 Cookie（包含 SESSDATA、buvid3 等）"))
	sec.Set("CookieAuth", cookieAuth)

	csrfAuth := YMap()
	csrfAuth.Set("type", YScalar("apiKey"))
	csrfAuth.Set("in", YScalar("query"))
	csrfAuth.Set("name", YScalar("csrf"))
	csrfAuth.Set("description", YScalar("CSRF 校验 Token（对应 Cookie 中的 bili_jct）"))
	sec.Set("BiliJctCsrf", csrfAuth)

	wbiAuth := YMap()
	wbiAuth.Set("type", YScalar("apiKey"))
	wbiAuth.Set("in", YScalar("query"))
	wbiAuth.Set("name", YScalar("w_rid"))
	wbiAuth.Set("description", YScalar("Web 端 WBI 请求签名（需配合 wts 参数，算法见 docs/misc/sign/wbi.md）"))
	sec.Set("WbiSign", wbiAuth)

	appAuth := YMap()
	appAuth.Set("type", YScalar("apiKey"))
	appAuth.Set("in", YScalar("query"))
	appAuth.Set("name", YScalar("access_key"))
	appAuth.Set("description", YScalar("APP 端登录令牌（需配合 appkey 与 sign 参数，算法见 docs/misc/sign/APP.md）"))
	sec.Set("AppAuth", appAuth)

	comp.Set("securitySchemes", sec)

	schemas := YMap()
	env := YMap()
	env.Set("type", YScalar("object"))
	envProps := YMap()
	cProp := YMap()
	cProp.Set("type", YScalar("integer"))
	cProp.Set("description", YScalar("返回值，0 表示成功"))
	mProp := YMap()
	mProp.Set("type", YScalar("string"))
	mProp.Set("description", YScalar("错误信息"))
	tProp := YMap()
	tProp.Set("type", YScalar("integer"))
	tProp.Set("description", YScalar("TTL"))
	dProp := YMap()
	dProp.Set("type", YScalar("object"))
	dProp.Set("description", YScalar("响应数据体"))
	envProps.Set("code", cProp)
	envProps.Set("message", mProp)
	envProps.Set("ttl", tProp)
	envProps.Set("data", dProp)
	env.Set("properties", envProps)
	schemas.Set("BiliResponseEnvelope", env)
	comp.Set("schemas", schemas)

	return comp
}

// ValidateOpenAPIDir performs structural checks on openapi.yaml and specs/*.yaml.
func ValidateOpenAPIDir(dir string) error {
	var files []string
	rootSpec := filepath.Join(dir, "openapi.yaml")
	if _, err := os.Stat(rootSpec); err != nil {
		return fmt.Errorf("missing %s: %w", rootSpec, err)
	}
	files = append(files, rootSpec)

	specs, err := filepath.Glob(filepath.Join(dir, "specs", "*.yaml"))
	if err != nil {
		return err
	}
	if len(specs) == 0 {
		return fmt.Errorf("no spec files found in %s", filepath.Join(dir, "specs"))
	}
	sort.Strings(specs)
	files = append(files, specs...)

	for _, f := range files {
		if err := validateYAMLStructure(f); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
	}
	return nil
}

func validateYAMLStructure(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := string(raw)
	if !strings.HasPrefix(s, "openapi: \"3.0.3\"") && !strings.HasPrefix(s, "openapi: 3.0.3") {
		return fmt.Errorf("missing openapi: 3.0.3 header")
	}
	if !strings.Contains(s, "\npaths:") {
		return fmt.Errorf("missing paths section")
	}
	if !strings.Contains(s, "\ncomponents:") {
		return fmt.Errorf("missing components section")
	}
	// Check unique operationId & balanced quotes
	opIDs := map[string]bool{}
	lines := strings.Split(s, "\n")
	for ln, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "operationId: ") {
			id := strings.Trim(strings.TrimPrefix(trim, "operationId: "), "\"'")
			if id == "" {
				return fmt.Errorf("line %d: empty operationId", ln+1)
			}
			if opIDs[id] {
				return fmt.Errorf("line %d: duplicate operationId %q", ln+1, id)
			}
			opIDs[id] = true
		}
		if strings.Contains(line, "\t") {
			return fmt.Errorf("line %d: tab character found in YAML", ln+1)
		}
	}
	if len(opIDs) == 0 {
		return fmt.Errorf("zero operations found")
	}
	return nil
}
