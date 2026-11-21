package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// wptCase is one test_valid_value / test_invalid_value call whose arguments
// are string literals.
type wptCase struct {
	Module   string `json:"m"`
	File     string `json:"f"`
	Valid    bool   `json:"ok"`
	Property string `json:"p"`
	Value    string `json:"v"`
	// BlinkFails marks cases listed as FAIL in Chromium's -expected.txt
	// baseline: Chrome itself does not pass them.
	BlinkFails bool `json:"bf,omitempty"`
}

var reCall = regexp.MustCompile(`\b(fuzzy_test_valid_color_property|fuzzy_test_valid_color|test_valid_value|test_invalid_value)\s*\(`)

func scanWPT(root string) ([]byte, error) {
	files, err := filepath.Glob(filepath.Join(root, "*", "parsing", "*.html"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var cases []wptCase
	for _, f := range files {
		base := filepath.Base(f)
		if !strings.Contains(base, "valid") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		src := string(b)
		mod := filepath.Base(filepath.Dir(filepath.Dir(f)))
		rel, _ := filepath.Rel(root, f)
		fails := blinkFailures(strings.TrimSuffix(f, ".html") + "-expected.txt")
		for _, loc := range reCall.FindAllStringSubmatchIndex(src, -1) {
			fn := src[loc[2]:loc[3]]
			// Skip the helper definitions themselves.
			if loc[0] >= 9 && strings.HasSuffix(src[:loc[0]], "function ") {
				continue
			}
			args, ok := parseArgs(src[loc[1]:])
			c := wptCase{Module: mod, File: rel}
			switch fn {
			case "test_valid_value", "test_invalid_value":
				if !ok || len(args) < 2 || args[0] == nil || args[1] == nil {
					continue
				}
				c.Property, c.Value, c.Valid = *args[0], *args[1], fn == "test_valid_value"
			case "fuzzy_test_valid_color":
				if !ok || len(args) < 1 || args[0] == nil {
					continue
				}
				c.Property, c.Value, c.Valid = "color", *args[0], true
			case "fuzzy_test_valid_color_property":
				if !ok || len(args) < 2 || args[0] == nil || args[1] == nil {
					continue
				}
				c.Property, c.Value, c.Valid = *args[0], *args[1], true
			}
			verb := "should set the property value"
			if !c.Valid {
				verb = "should not set the property value"
			}
			if fails["e.style['"+c.Property+"'] = \""+c.Value+"\" "+verb] {
				c.BlinkFails = true
			}
			cases = append(cases, c)
		}
	}
	var out strings.Builder
	out.WriteString("[\n")
	for i, c := range cases {
		j, _ := json.Marshal(c)
		out.Write(j)
		if i+1 < len(cases) {
			out.WriteString(",")
		}
		out.WriteString("\n")
	}
	out.WriteString("]\n")
	return []byte(out.String()), nil
}

func blinkFailures(path string) map[string]bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	m := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "[FAIL] ") {
			m[strings.TrimPrefix(l, "[FAIL] ")] = true
		}
	}
	return m
}

// parseArgs reads a JS argument list after the opening parenthesis. Each
// argument that is a string literal (or a + concatenation of literals) is
// returned; any other expression yields nil. ok is false when the list
// could not be scanned.
func parseArgs(s string) (args []*string, ok bool) {
	i := 0
	skipWS := func() {
		for i < len(s) {
			if s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' {
				i++
			} else if strings.HasPrefix(s[i:], "//") {
				for i < len(s) && s[i] != '\n' {
					i++
				}
			} else if strings.HasPrefix(s[i:], "/*") {
				j := strings.Index(s[i+2:], "*/")
				if j < 0 {
					i = len(s)
					return
				}
				i += j + 4
			} else {
				return
			}
		}
	}
	for n := 0; n < 3; n++ {
		skipWS()
		if i >= len(s) {
			return args, false
		}
		if s[i] == ')' {
			return args, true
		}
		var val strings.Builder
		literal := true
		parts := 0
		for {
			skipWS()
			if i >= len(s) {
				return args, false
			}
			q := s[i]
			if q != '"' && q != '\'' && q != '`' {
				literal = false
				break
			}
			i++
			for i < len(s) && s[i] != q {
				if q == '`' && s[i] == '$' && i+1 < len(s) && s[i+1] == '{' {
					literal = false
				}
				if s[i] == '\\' && i+1 < len(s) {
					i++
					switch s[i] {
					case 'n':
						val.WriteByte('\n')
					case 't':
						val.WriteByte('\t')
					case 'u':
						if i+4 < len(s) {
							var r rune
							for _, h := range s[i+1 : i+5] {
								r = r*16 + hexVal(h)
							}
							val.WriteRune(r)
							i += 4
						}
					case '\n':
					default:
						val.WriteByte(s[i])
					}
					i++
					continue
				}
				val.WriteByte(s[i])
				i++
			}
			i++
			parts++
			skipWS()
			if i < len(s) && s[i] == '+' {
				i++
				continue
			}
			break
		}
		if literal && parts > 0 {
			v := val.String()
			args = append(args, &v)
		} else {
			args = append(args, nil)
		}
		// Skip the rest of this argument (non-literal expressions).
		depth := 0
		for i < len(s) {
			c := s[i]
			if depth == 0 && (c == ',' || c == ')') {
				break
			}
			switch c {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
			case '"', '\'', '`':
				j := i + 1
				for j < len(s) && s[j] != c {
					if s[j] == '\\' {
						j++
					}
					j++
				}
				i = j
			}
			i++
		}
		if i >= len(s) {
			return args, false
		}
		if s[i] == ')' {
			return args, true
		}
		i++ // comma
	}
	return args, true
}

func hexVal(r rune) rune {
	switch {
	case r >= '0' && r <= '9':
		return r - '0'
	case r >= 'a' && r <= 'f':
		return r - 'a' + 10
	case r >= 'A' && r <= 'F':
		return r - 'A' + 10
	}
	return 0
}
