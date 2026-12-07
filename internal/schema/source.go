package schema

import "strings"

// Source names the table and column a result column was read from.
// Table is empty when the column is an expression or cannot be resolved.
type Source struct {
	Table  string
	Column string
}

// ColumnSources maps each result column of a SELECT to the table column it
// comes from, using the schema to resolve aliases and "*" expansions. The
// result has exactly len(cols) entries; an entry with an empty Table means
// the source is unknown. If the select list cannot be lined up with cols
// (for example the schema is stale), every entry is unknown.
func ColumnSources(stmt string, cols []string, s *Schema) []Source {
	out := make([]Source, len(cols))
	if len(cols) == 0 || s == nil {
		return out
	}
	toks := tokenize(stmt)

	// Find the top-level SELECT and its matching top-level FROM.
	sel, from := -1, -1
	depth := 0
	for i, t := range toks {
		switch t.text {
		case "(":
			depth++
		case ")":
			depth--
		}
		if depth != 0 {
			continue
		}
		kw := strings.ToUpper(t.text)
		if sel < 0 && kw == "SELECT" {
			sel = i
		} else if sel >= 0 && kw == "FROM" {
			from = i
			break
		}
	}
	if sel < 0 || from < 0 {
		return out
	}

	refs, aliases := tableRefs(stmt, s)
	items := splitSelectList(toks[sel+1 : from])

	var entries []Source
	for _, item := range items {
		// The tokenizer splits "e.*" into "e." and "*": join them back.
		if len(item) == 2 && item[1].text == "*" && strings.HasSuffix(item[0].text, ".") {
			item = []token{{text: item[0].text + "*", start: item[0].start}}
		}
		expr := item
		if n := len(item); n >= 3 && strings.EqualFold(item[n-2].text, "AS") {
			expr = item[:n-2]
		} else if n == 2 {
			expr = item[:1] // "col alias"
		}
		if len(expr) != 1 {
			entries = append(entries, Source{}) // expression or function call
			continue
		}
		name := expr[0].text
		if name == "*" || strings.HasSuffix(name, ".*") {
			var tables []*Table
			if name == "*" {
				tables = refs
			} else {
				tables = []*Table{resolveTable(strings.TrimSuffix(name, ".*"), aliases, s)}
			}
			for _, t := range tables {
				if t == nil {
					continue
				}
				for _, c := range t.Columns {
					entries = append(entries, Source{Table: t.Name, Column: c.Name})
				}
			}
			continue
		}
		qual, col := "", unquote(name)
		if i := strings.LastIndex(name, "."); i >= 0 {
			qual, col = name[:i], unquote(name[i+1:])
		}
		var t *Table
		if qual != "" {
			t = resolveTable(qual, aliases, s)
		} else if len(refs) == 1 {
			t = refs[0]
		} else {
			for _, r := range refs {
				if hasColumn(r, col) {
					if t != nil {
						t = nil // ambiguous
						break
					}
					t = r
				}
			}
		}
		if t == nil {
			entries = append(entries, Source{Column: col})
			continue
		}
		entries = append(entries, Source{Table: t.Name, Column: col})
	}

	if len(entries) != len(cols) {
		return out
	}
	copy(out, entries)
	return out
}

// Qualified returns "table.column", or just the column when the table is unknown.
func (src Source) Qualified(fallback string) string {
	if src.Table == "" {
		return fallback
	}
	return src.Table + "." + src.Column
}

// splitSelectList splits the tokens of a select list at top-level commas.
// A leading DISTINCT is dropped.
func splitSelectList(toks []token) [][]token {
	if len(toks) > 0 && strings.EqualFold(toks[0].text, "DISTINCT") {
		toks = toks[1:]
	}
	var items [][]token
	depth, start := 0, 0
	for i, t := range toks {
		switch t.text {
		case "(":
			depth++
		case ")":
			depth--
		case ",":
			if depth == 0 {
				items = append(items, toks[start:i])
				start = i + 1
			}
		}
	}
	if start < len(toks) {
		items = append(items, toks[start:])
	}
	return items
}

func resolveTable(qual string, aliases map[string]*Table, s *Schema) *Table {
	if t, ok := aliases[strings.ToLower(unquote(qual))]; ok {
		return t
	}
	return s.Lookup(qual)
}

func hasColumn(t *Table, col string) bool {
	for _, c := range t.Columns {
		if strings.EqualFold(c.Name, col) {
			return true
		}
	}
	return false
}
