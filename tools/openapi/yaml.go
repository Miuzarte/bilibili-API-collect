package main

import (
	"fmt"
	"strconv"
	"strings"
)

// YAMLDoc is a lightweight ordered key-value / array / scalar AST for deterministic YAML output.
type YAMLKind int

const (
	YAMLScalar YAMLKind = iota
	YAMLMap
	YAMLSeq
)

type YAMLKV struct {
	Key string
	Val *YAMLNode
}

type YAMLNode struct {
	Kind  YAMLKind
	Val   any
	Map   []YAMLKV
	Seq   []*YAMLNode
}

func YMap() *YAMLNode { return &YAMLNode{Kind: YAMLMap} }
func YSeq() *YAMLNode { return &YAMLNode{Kind: YAMLSeq} }
func YScalar(v any) *YAMLNode {
	return &YAMLNode{Kind: YAMLScalar, Val: v}
}

func (n *YAMLNode) Set(k string, v *YAMLNode) {
	if n == nil || v == nil {
		return
	}
	for i := range n.Map {
		if n.Map[i].Key == k {
			n.Map[i].Val = v
			return
		}
	}
	n.Map = append(n.Map, YAMLKV{Key: k, Val: v})
}

func (n *YAMLNode) Add(v *YAMLNode) {
	if n == nil || v == nil {
		return
	}
	n.Seq = append(n.Seq, v)
}

func MarshalYAML(n *YAMLNode) string {
	var b strings.Builder
	writeYAML(&b, n, 0, false)
	if !strings.HasSuffix(b.String(), "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

func writeYAML(b *strings.Builder, n *YAMLNode, indent int, inSeqItem bool) {
	if n == nil {
		b.WriteString("null\n")
		return
	}
	switch n.Kind {
	case YAMLScalar:
		writeYAMLScalar(b, n.Val, indent)
		b.WriteByte('\n')
	case YAMLMap:
		if len(n.Map) == 0 {
			b.WriteString("{}\n")
			return
		}
		for i, kv := range n.Map {
			if i > 0 || !inSeqItem {
				writeIndent(b, indent)
			}
			b.WriteString(formatYAMLKey(kv.Key))
			b.WriteByte(':')
			if kv.Val == nil {
				b.WriteString(" null\n")
				continue
			}
			switch kv.Val.Kind {
			case YAMLScalar:
				b.WriteByte(' ')
				writeYAMLScalar(b, kv.Val.Val, indent+2)
				b.WriteByte('\n')
			case YAMLMap:
				if len(kv.Val.Map) == 0 {
					b.WriteString(" {}\n")
				} else {
					b.WriteByte('\n')
					writeYAML(b, kv.Val, indent+2, false)
				}
			case YAMLSeq:
				if len(kv.Val.Seq) == 0 {
					b.WriteString(" []\n")
				} else {
					b.WriteByte('\n')
					writeYAML(b, kv.Val, indent+2, false)
				}
			}
		}
	case YAMLSeq:
		if len(n.Seq) == 0 {
			b.WriteString("[]\n")
			return
		}
		for _, item := range n.Seq {
			writeIndent(b, indent)
			b.WriteString("- ")
			if item == nil {
				b.WriteString("null\n")
				continue
			}
			switch item.Kind {
			case YAMLScalar:
				writeYAMLScalar(b, item.Val, indent+2)
				b.WriteByte('\n')
			case YAMLMap:
				if len(item.Map) == 0 {
					b.WriteString("{}\n")
				} else {
					writeYAML(b, item, indent+2, true)
				}
			case YAMLSeq:
				if len(item.Seq) == 0 {
					b.WriteString("[]\n")
				} else {
					b.WriteByte('\n')
					writeYAML(b, item, indent+2, false)
				}
			}
		}
	}
}

func writeIndent(b *strings.Builder, n int) {
	for i := 0; i < n; i++ {
		b.WriteByte(' ')
	}
}

func formatYAMLKey(k string) string {
	if needsYAMLQuoting(k, true) {
		return strconv.Quote(k)
	}
	return k
}

func writeYAMLScalar(b *strings.Builder, v any, indent int) {
	switch val := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if val {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case int:
		b.WriteString(strconv.Itoa(val))
	case int64:
		b.WriteString(strconv.FormatInt(val, 10))
	case float64:
		b.WriteString(strconv.FormatFloat(val, 'f', -1, 64))
	case string:
		if strings.Contains(val, "\n") && !containsControlCharsExceptLF(val) {
			val = strings.TrimRight(val, " \t\n")
			if !strings.Contains(val, "\n") {
				if needsYAMLQuoting(val, false) {
					b.WriteString(strconv.Quote(val))
				} else {
					b.WriteString(val)
				}
				return
			}
			b.WriteString("|-\n")
			lines := strings.Split(val, "\n")
			for li, line := range lines {
				if strings.TrimSpace(line) != "" {
					writeIndent(b, indent)
					b.WriteString(line)
				}
				if li < len(lines)-1 {
					b.WriteByte('\n')
				}
			}
			return
		}
		if needsYAMLQuoting(val, false) {
			b.WriteString(strconv.Quote(val))
		} else {
			b.WriteString(val)
		}
	default:
		s := fmt.Sprint(val)
		b.WriteString(strconv.Quote(s))
	}
}

func containsControlCharsExceptLF(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 && c != '\n' && c != '\t' {
			return true
		}
	}
	return false
}

func needsYAMLQuoting(s string, isKey bool) bool {
	if s == "" {
		return true
	}
	if strings.TrimSpace(s) != s {
		return true
	}
	low := strings.ToLower(s)
	switch low {
	case "true", "false", "null", "~", "yes", "no", "on", "off", "y", "n":
		return true
	}
	// Numeric-looking strings must be quoted so they stay strings in YAML 1.1/1.2
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return true
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0o") {
		return true
	}
	if strings.ContainsAny(s, "\r\n\t\"'\\`{}[]!#&*?|>-@%,") {
		return true
	}
	if strings.Contains(s, ": ") || strings.HasSuffix(s, ":") {
		return true
	}
	if isKey && (strings.HasPrefix(s, "/") || strings.Contains(s, " ")) {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
