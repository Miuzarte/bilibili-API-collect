package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWbiMixinAndSignVector(t *testing.T) {
	imgKey := "7cd084941338484aae1ad9425b84077c"
	subKey := "4932caff0ff746eab6f01bf08b70ac45"
	mixin := GenMixinKey(imgKey, subKey)
	const wantMixin = "ea1db124af3c7062474693fa704f4ff8"
	if mixin != wantMixin {
		t.Fatalf("GenMixinKey = %q, want %q", mixin, wantMixin)
	}

	signer := &WbiSigner{ImgKey: imgKey, SubKey: subKey, MixinKey: mixin}
	signed := signer.SignParamsAt(map[string]string{
		"foo": "114",
		"bar": "514",
		"zab": "1919810",
	}, 1702204169)

	const wantWRid = "8f6f2b5b3d485fe1886cec6a0be8c5d4"
	if signed["w_rid"] != wantWRid {
		t.Fatalf("w_rid = %q, want %q", signed["w_rid"], wantWRid)
	}
}

func TestAppSignVector(t *testing.T) {
	signed := AppSign(map[string]string{
		"id":   "114514",
		"str":  "1919810",
		"test": "いいよ，こいよ",
	}, "1d8b6e7d45233436", "560c52ccd288fed045859ed18bffd973")

	const wantSign = "01479cf20504d865519ac50f33ba3a7d"
	if signed["sign"] != wantSign {
		t.Fatalf("AppSign = %q, want %q", signed["sign"], wantSign)
	}
}

func TestParseAllDocsAndSafetyClassification(t *testing.T) {
	docsDir := filepath.Join("..", "..", "docs")
	eps, err := ParseAllDocs(docsDir)
	if err != nil {
		t.Fatalf("ParseAllDocs failed: %v", err)
	}
	if len(eps) < 550 {
		t.Fatalf("expected >= 550 endpoints, got %d", len(eps))
	}

	// Verify unique operation IDs
	seen := map[string]bool{}
	for _, ep := range eps {
		if ep.ID == "" {
			t.Fatalf("empty operationId for %s", ep.RawURL)
		}
		if seen[ep.ID] {
			t.Fatalf("duplicate operationId %q", ep.ID)
		}
		seen[ep.ID] = true

		// Safety invariant: POST/PUT/DELETE except manga read RPCs must be MUTATING_OR_AUTH
		if ep.Method != "GET" && ep.Host != "manga.bilibili.com" {
			if c := ClassifyEndpointSafety(ep); c != "MUTATING_OR_AUTH" {
				t.Fatalf("non-GET %s %s classified as %s", ep.Method, ep.RawURL, c)
			}
		}
	}
}

func TestYAMLQuotingSafety(t *testing.T) {
	doc := YMap()
	doc.Set("openapi", YScalar("3.0.3"))
	doc.Set("boolStr", YScalar("yes"))
	doc.Set("numStr", YScalar("12345"))
	doc.Set("colonStr", YScalar("a: b"))
	doc.Set("multi", YScalar("line1\nline2"))

	out := MarshalYAML(doc)
	if !strings.Contains(out, "\"yes\"") {
		t.Fatalf("expected \"yes\" to be quoted in YAML:\n%s", out)
	}
	if !strings.Contains(out, "\"12345\"") {
		t.Fatalf("expected \"12345\" to be quoted in YAML:\n%s", out)
	}
	if !strings.Contains(out, "|-") {
		t.Fatalf("expected |- multiline string in YAML:\n%s", out)
	}
}

func TestValidateGeneratedOpenAPI(t *testing.T) {
	outDir := filepath.Join("..", "..", "openapi")
	if _, err := os.Stat(filepath.Join(outDir, "openapi.yaml")); os.IsNotExist(err) {
		t.Skip("openapi/openapi.yaml not generated yet")
	}
	if err := ValidateOpenAPIDir(outDir); err != nil {
		t.Fatalf("ValidateOpenAPIDir failed: %v", err)
	}
}
