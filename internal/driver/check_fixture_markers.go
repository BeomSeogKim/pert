package driver

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/registry"
	"pert/internal/source"
)

// J25–J30: the formatter recognizes the same grammar, but does not expose
// the fields or resolve the locator to a primary span.
var fixtureMarkerSyntax = regexp.MustCompile(`^//~ ([A-Z]+\.[0-9]{4})((?: (?:rule|target|as)=[A-Za-z0-9_-]+)*) (\^)?"((?:[^"\\]|\\["\\])+)"(?:#([0-9]+))?(\.\.|\^)?$`)
var fixtureAnchor = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var fixtureUnquote = strings.NewReplacer(`\"`, `"`, `\\`, `\`)

type fixtureMarker struct {
	code, rule, target, label string
	span                      diag.Span
	beyondLine                bool
}

func fixtureMarkers(files []*source.File, targets []string, pkg, rule, witness string) ([]fixtureMarker, []diag.Occurrence) {
	var markers []fixtureMarker
	var ds []diag.Occurrence
	anchors := 0
	validAnchor := false
	for _, file := range files {
		text := string(file.Bytes)
		_, comments, _ := lex.Scan(file)
		// Consecutive marker lines refer to the same preceding physical line.
		marked, next := -1, -1
		for _, comment := range comments {
			if !strings.HasPrefix(comment.Text, "//~") {
				continue
			}
			start := strings.LastIndexByte(text[:comment.Span.Start], '\n') + 1
			if start != next {
				marked = -1
				if start != 0 {
					marked = strings.LastIndexByte(text[:start-1], '\n') + 1
				}
			}
			next = -1
			if end := strings.IndexByte(text[comment.Span.End:], '\n'); end >= 0 {
				next = comment.Span.End + end + 1
			}

			marker, code := readFixtureMarker(comment, text, start, marked, targets, pkg)
			if code != "" {
				msg := "Invalid fixture marker."
				if code == "FIXTURE.0002" {
					msg = "The fixture marker does not locate an unambiguous occurrence."
				}
				ds = append(ds, diag.At(code, diag.Error, comment.Span, msg))
				continue
			}
			if marker.label == witness {
				anchors++
				validAnchor = marker.code == "RULE.0001" && marker.rule == pkg+"::"+rule
			}
			markers = append(markers, marker)
		}
	}
	if len(ds) == 0 && (anchors != 1 || !validAnchor) {
		ds = append(ds, fixtureFailure("FIXTURE.0003", "The failing fixture must label exactly one expected violation of its rule as "+witness+"."))
	}
	return markers, ds
}

func readFixtureMarker(comment lex.Token, text string, start, marked int, targets []string, pkg string) (fixtureMarker, string) {
	m := fixtureMarkerSyntax.FindStringSubmatch(comment.Text)
	if m == nil || strings.Trim(text[start:comment.Span.Start], " \t") != "" || (m[3] != "" && m[6] != "") {
		return fixtureMarker{}, "FIXTURE.0001"
	}
	entry, ok := registry.Lookup(m[1])
	if !ok || entry.Severity != "error" || entry.Fixture != "M" {
		return fixtureMarker{}, "FIXTURE.0001"
	}
	marker := fixtureMarker{code: m[1]}
	seen := map[string]bool{}
	for _, field := range strings.Fields(m[2]) {
		key, value, _ := strings.Cut(field, "=")
		if seen[key] {
			return fixtureMarker{}, "FIXTURE.0001"
		}
		seen[key] = true
		switch key {
		case "rule":
			if !lex.IsIdent(value) {
				return fixtureMarker{}, "FIXTURE.0001"
			}
			marker.rule = pkg + "::" + value
		case "target":
			if !slices.Contains(targets, value) {
				return fixtureMarker{}, "FIXTURE.0001"
			}
			marker.target = value
		case "as":
			if marker.code != "RULE.0001" || !fixtureAnchor.MatchString(value) {
				return fixtureMarker{}, "FIXTURE.0001"
			}
			marker.label = value
		}
	}
	switch marker.code {
	case "RULE.0001", "RULE.0002", "RULE.0007":
		if marker.rule == "" {
			return fixtureMarker{}, "FIXTURE.0001"
		}
	default:
		if marker.rule != "" && !strings.HasPrefix(marker.code, "RULE.") {
			return fixtureMarker{}, "FIXTURE.0001"
		}
	}
	if marked < 0 {
		return fixtureMarker{}, "FIXTURE.0002"
	}
	lineEnd := marked + strings.IndexByte(text[marked:start], '\n')
	line := strings.TrimSuffix(text[marked:lineEnd], "\r")
	quoted := fixtureUnquote.Replace(m[4])
	matches := locatorMatches(line, quoted)
	index := 1
	if m[5] == "" {
		if len(matches) != 1 {
			return fixtureMarker{}, "FIXTURE.0002"
		}
	} else {
		var err error
		index, err = strconv.Atoi(m[5])
		if err != nil || index <= 0 || index > len(matches) {
			return fixtureMarker{}, "FIXTURE.0002"
		}
	}
	match := matches[index-1]
	lo, hi := marked+match.start, marked+match.end
	switch {
	case m[3] == "^":
		hi = lo
	case m[6] == "^":
		lo = hi
	case m[6] == "..":
		hi = lineEnd
		marker.beyondLine = true
	}
	marker.span = diag.Span{Path: comment.Span.File.Path, Start: lo, End: hi}
	return marker, ""
}

type locatorMatch struct{ start, end int }

// J27: token matches may cross different whitespace; byte matches catch
// substrings within a token, and lines or quotations that cannot tokenize.
func locatorMatches(line, quoted string) []locatorMatch {
	lineTokens, lineErrors := lex.Lex(&source.File{Bytes: []byte(line)})
	quoteTokens, quoteErrors := lex.Lex(&source.File{Bytes: []byte(quoted)})
	var candidates []locatorMatch
	lineTokens = lineTokens[:len(lineTokens)-1]
	quoteTokens = quoteTokens[:len(quoteTokens)-1]
	if len(lineErrors) == 0 && len(quoteErrors) == 0 && len(quoteTokens) != 0 {
		for i := 0; i+len(quoteTokens) <= len(lineTokens); i++ {
			window := lineTokens[i : i+len(quoteTokens)]
			if slices.EqualFunc(window, quoteTokens, func(a, b lex.Token) bool { return a.Kind == b.Kind && a.Text == b.Text }) {
				candidates = append(candidates, locatorMatch{window[0].Span.Start, window[len(window)-1].Span.End})
			}
		}
	}
	for offset := 0; offset < len(line); {
		start := strings.Index(line[offset:], quoted)
		if start < 0 {
			break
		}
		start += offset
		candidates = append(candidates, locatorMatch{start, start + len(quoted)})
		offset = start + 1
	}
	slices.SortFunc(candidates, func(a, b locatorMatch) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(b.end, a.end))
	})
	end := 0
	return slices.DeleteFunc(candidates, func(match locatorMatch) bool {
		if match.start < end {
			return true
		}
		end = match.end
		return false
	})
}

// J25, J28: consume one actual error per marker. Match exact spans first
// so a start-only marker cannot consume an error needed by an exact match.
func matchFixtureErrors(markers []fixtureMarker, errors []diag.Occurrence, target string) bool {
	used := make([]bool, len(errors))
	matched := 0
	for _, beyond := range []bool{false, true} {
		for _, marker := range markers {
			if (marker.target != "" && marker.target != target) || marker.beyondLine != beyond {
				continue
			}
			found := false
			for i, d := range errors {
				span, ok := d.Span.(diag.Span)
				if used[i] || d.Code != marker.code || d.Rule != marker.rule || !ok ||
					span.Path != marker.span.Path || span.Start != marker.span.Start {
					continue
				}
				if (beyond && span.End > marker.span.End) || (!beyond && span.End == marker.span.End) {
					used[i] = true
					matched++
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return matched == len(errors)
}
