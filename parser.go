package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type token struct {
	text   string
	quoted bool
}

func normalizeCommand(sql string) string {
	return strings.ToUpper(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(sql), ";")))
}

type parser struct {
	tokens []token
	pos    int
	err    error
}

func lex(sql string) ([]token, error) {
	var ts []token
	for i := 0; i < len(sql); {
		c := sql[i]
		if c == ' ' || c == '\n' || c == '\t' || c == '\r' {
			i++
			continue
		}
		if c == '\'' {
			i++
			var b strings.Builder
			closed := false
			for i < len(sql) {
				if sql[i] == '\'' {
					if i+1 < len(sql) && sql[i+1] == '\'' {
						b.WriteByte('\'')
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				b.WriteByte(sql[i])
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string")
			}
			ts = append(ts, token{b.String(), true})
			continue
		}
		if strings.ContainsRune("(),*;=<>", rune(c)) {
			start := i
			i++
			if (c == '<' || c == '>') && i < len(sql) && sql[i] == '=' {
				i++
			}
			ts = append(ts, token{text: sql[start:i]})
			continue
		}
		start := i
		for i < len(sql) && !strings.ContainsRune(" \n\t\r(),*;=<>'", rune(sql[i])) {
			i++
		}
		if i == start {
			return nil, fmt.Errorf("unexpected character %q", c)
		}
		ts = append(ts, token{text: sql[start:i]})
	}
	if len(ts) > 0 && ts[len(ts)-1].text == ";" && !ts[len(ts)-1].quoted {
		ts = ts[:len(ts)-1]
	}
	return ts, nil
}
func parse(sql string) (*parser, error) { t, e := lex(sql); return &parser{tokens: t}, e }
func (p *parser) peek(s string) bool {
	return p.pos < len(p.tokens) && !p.tokens[p.pos].quoted && strings.EqualFold(p.tokens[p.pos].text, s)
}
func (p *parser) take() token {
	if p.pos >= len(p.tokens) {
		p.err = fmt.Errorf("unexpected end of SQL")
		return token{}
	}
	t := p.tokens[p.pos]
	p.pos++
	return t
}
func (p *parser) accept(s string) bool {
	if p.peek(s) {
		p.pos++
		return true
	}
	return false
}
func (p *parser) need(s string) {
	if !p.accept(s) {
		p.err = fmt.Errorf("expected %s", s)
	}
}
func (p *parser) ident() string {
	t := p.take()
	s := strings.ToLower(t.text)
	if t.quoted || s == "" {
		p.err = fmt.Errorf("expected identifier")
		return ""
	}
	for i, c := range s {
		if !(c >= 'a' && c <= 'z' || c == '_' || i > 0 && c >= '0' && c <= '9') {
			p.err = fmt.Errorf("invalid identifier %q", s)
			return ""
		}
	}
	return s
}
func (p *parser) value() Value {
	t := p.take()
	if t.quoted {
		return Value{Kind: "TEXT", Text: t.text}
	}
	n, e := strconv.ParseInt(t.text, 10, 64)
	if e != nil {
		p.err = fmt.Errorf("expected integer or quoted text")
		return Value{}
	}
	return Value{Kind: "INT", Int: n}
}
func (p *parser) end() error {
	if p.err != nil {
		return p.err
	}
	if p.pos != len(p.tokens) {
		return fmt.Errorf("unexpected token %q", p.tokens[p.pos].text)
	}
	return nil
}

type predicate struct {
	col, op string
	val     Value
}

func (p *parser) where() *predicate {
	if !p.accept("WHERE") {
		return nil
	}
	col := p.ident()
	op := p.take().text
	if op != "=" && op != "<" && op != ">" && op != "<=" && op != ">=" {
		p.err = fmt.Errorf("invalid comparison")
	}
	return &predicate{col, op, p.value()}
}
func (w *predicate) matches(r Row) bool {
	if w == nil {
		return true
	}
	c := compare(r[w.col], w.val)
	return w.op == "=" && c == 0 || w.op == "<" && c < 0 || w.op == ">" && c > 0 ||
		w.op == "<=" && c <= 0 || w.op == ">=" && c >= 0
}
func validateWhere(t *Table, w *predicate) error {
	if w != nil && t.Types[w.col] != w.val.Kind {
		return fmt.Errorf("unknown column or type mismatch: %s", w.col)
	}
	return nil
}
func candidates(t *Table, w *predicate, scan bool) ([]int64, string) {
	if w != nil && !scan && t.Indexes[w.col] != nil {
		return t.Indexes[w.col].Search(w.op, w.val), "index"
	}
	ids := make([]int64, 0, len(t.Rows))
	for id := range t.Rows {
		ids = append(ids, id)
	}
	return ids, "scan"
}
func rebuild(t *Table) error {
	indexes := map[string]*Tree{}
	for col := range t.Indexes {
		indexes[col] = NewTree()
	}
	seen := map[Value]bool{}
	for id, row := range t.Rows {
		if seen[row[t.Primary]] {
			return fmt.Errorf("duplicate primary key")
		}
		seen[row[t.Primary]] = true
		for col, idx := range indexes {
			idx.Insert(row[col], id)
		}
	}
	t.Indexes = indexes
	return nil
}
func isSelect(sql string) bool {
	f := strings.Fields(sql)
	return len(f) > 0 && (strings.EqualFold(f[0], "SELECT") || strings.EqualFold(f[0], "EXPLAIN"))
}
func selectSQL(s State, sql string, scan bool) (any, error) {
	p, err := parse(sql)
	if err != nil {
		return nil, err
	}
	explain := p.accept("EXPLAIN")
	p.need("SELECT")
	var cols []string
	if p.accept("*") {
		cols = nil
	} else {
		for {
			cols = append(cols, p.ident())
			if !p.accept(",") {
				break
			}
		}
	}
	p.need("FROM")
	name := p.ident()
	w := p.where()
	if err = p.end(); err != nil {
		return nil, err
	}
	t := s[name]
	if t == nil {
		return nil, fmt.Errorf("unknown table %s", name)
	}
	if err = validateWhere(t, w); err != nil {
		return nil, err
	}
	if cols == nil {
		cols = t.Columns
	}
	for _, c := range cols {
		if _, ok := t.Types[c]; !ok {
			return nil, fmt.Errorf("unknown column %s", c)
		}
	}
	ids, plan := candidates(t, w, scan)
	if explain {
		return map[string]any{"plan": plan}, nil
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	rows := []Row{}
	for _, id := range ids {
		r := t.Rows[id]
		if !w.matches(r) {
			continue
		}
		out := Row{}
		for _, c := range cols {
			out[c] = r[c]
		}
		rows = append(rows, out)
	}
	return map[string]any{"plan": plan, "rows": rows}, nil
}
func apply(s State, sql string) (any, error) {
	p, err := parse(sql)
	if err != nil {
		return nil, err
	}
	if p.accept("CREATE") {
		if p.accept("TABLE") {
			name := p.ident()
			p.need("(")
			t := &Table{Types: map[string]string{}, Rows: map[int64]Row{}, Indexes: map[string]*Tree{}}
			for {
				col := p.ident()
				typ := strings.ToUpper(p.take().text)
				if typ != "INT" && typ != "TEXT" {
					return nil, fmt.Errorf("unsupported type %s", typ)
				}
				if _, ok := t.Types[col]; ok {
					return nil, fmt.Errorf("duplicate column")
				}
				t.Columns = append(t.Columns, col)
				t.Types[col] = typ
				if p.accept("PRIMARY") {
					p.need("KEY")
					if t.Primary != "" {
						return nil, fmt.Errorf("multiple primary keys")
					}
					t.Primary = col
				}
				if !p.accept(",") {
					break
				}
			}
			p.need(")")
			if err = p.end(); err != nil {
				return nil, err
			}
			if s[name] != nil || t.Primary == "" {
				return nil, fmt.Errorf("table exists or primary key missing")
			}
			t.Indexes[t.Primary] = NewTree()
			s[name] = t
			return "CREATE TABLE", nil
		}
		p.need("INDEX")
		_ = p.ident()
		p.need("ON")
		name := p.ident()
		p.need("(")
		col := p.ident()
		p.need(")")
		if err = p.end(); err != nil {
			return nil, err
		}
		t := s[name]
		if t == nil || t.Types[col] == "" {
			return nil, fmt.Errorf("unknown table or column")
		}
		idx := NewTree()
		for id, r := range t.Rows {
			idx.Insert(r[col], id)
		}
		t.Indexes[col] = idx
		return "CREATE INDEX", nil
	}
	if p.accept("INSERT") {
		p.need("INTO")
		name := p.ident()
		t := s[name]
		if t == nil {
			return nil, fmt.Errorf("unknown table")
		}
		cols := t.Columns
		if p.accept("(") {
			cols = nil
			for {
				cols = append(cols, p.ident())
				if !p.accept(",") {
					break
				}
			}
			p.need(")")
		}
		p.need("VALUES")
		p.need("(")
		vals := []Value{}
		for {
			vals = append(vals, p.value())
			if !p.accept(",") {
				break
			}
		}
		p.need(")")
		if err = p.end(); err != nil {
			return nil, err
		}
		if len(cols) != len(vals) || len(cols) != len(t.Columns) {
			return nil, fmt.Errorf("all columns required")
		}
		r := Row{}
		for i, c := range cols {
			if t.Types[c] != vals[i].Kind {
				return nil, fmt.Errorf("invalid column or type: %s", c)
			}
			r[c] = vals[i]
		}
		if len(r) != len(t.Columns) || len(t.Indexes[t.Primary].Search("=", r[t.Primary])) > 0 {
			return nil, fmt.Errorf("duplicate column or primary key")
		}
		t.Next++
		t.Rows[t.Next] = r
		for col, idx := range t.Indexes {
			idx.Insert(r[col], t.Next)
		}
		return 1, nil
	}
	update := p.accept("UPDATE")
	if !update {
		p.need("DELETE")
		p.need("FROM")
	}
	name := p.ident()
	t := s[name]
	if t == nil {
		return nil, fmt.Errorf("unknown table or statement")
	}
	changes := Row{}
	if update {
		p.need("SET")
		for {
			c := p.ident()
			p.need("=")
			changes[c] = p.value()
			if !p.accept(",") {
				break
			}
		}
	}
	w := p.where()
	if err = p.end(); err != nil {
		return nil, err
	}
	if err = validateWhere(t, w); err != nil {
		return nil, err
	}
	for c, v := range changes {
		if t.Types[c] != v.Kind {
			return nil, fmt.Errorf("invalid column or type: %s", c)
		}
	}
	// Stage mutations so a failed primary-key check leaves the transaction unchanged.
	old := t.Rows
	t.Rows = map[int64]Row{}
	count := 0
	for id, r := range old {
		if w.matches(r) {
			count++
			if !update {
				continue
			}
			nr := Row{}
			for c, v := range r {
				nr[c] = v
			}
			for c, v := range changes {
				nr[c] = v
			}
			t.Rows[id] = nr
		} else {
			t.Rows[id] = r
		}
	}
	if err = rebuild(t); err != nil {
		t.Rows = old
		return nil, err
	}
	return count, nil
}
