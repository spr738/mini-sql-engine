package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func must(t *testing.T, s *Session, q string) any {
	t.Helper()
	r, e := s.Exec(q)
	if e != nil {
		t.Fatalf("%s: %v", q, e)
	}
	return r
}
func openTest(t *testing.T) (*Engine, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "db.wal")
	e, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return e, p
}
func TestCRUDAndIndex(t *testing.T) {
	e, _ := openTest(t)
	defer e.Close()
	s := e.Session()
	must(t, s, "CREATE TABLE books (id INT PRIMARY KEY, title TEXT, copies INT)")
	must(t, s, "BEGIN")
	for i := 0; i < 300; i++ {
		must(t, s, fmt.Sprintf("INSERT INTO books VALUES (%d, 'book', %d)", i, i%5))
	}
	must(t, s, "COMMIT")
	must(t, s, "CREATE INDEX copies_idx ON books (copies)")
	result := must(t, s, "SELECT id FROM books WHERE copies = 3").(map[string]any)
	if result["plan"] != "index" || len(result["rows"].([]Row)) != 60 {
		t.Fatal(result)
	}
	must(t, s, "UPDATE books SET title = 'a''b' WHERE id = 4")
	must(t, s, "DELETE FROM books WHERE id >= 290")
	if _, err := s.Exec("INSERT INTO books VALUES (4, 'duplicate', 0)"); err == nil {
		t.Fatal("duplicate accepted")
	}
	result = must(t, s, "SELECT title FROM books WHERE id = 4").(map[string]any)
	if result["rows"].([]Row)[0]["title"].Text != "a'b" {
		t.Fatal(result)
	}
}
func TestTransactionsAndRecovery(t *testing.T) {
	e, path := openTest(t)
	s := e.Session()
	must(t, s, "CREATE TABLE t (id INT PRIMARY KEY, name TEXT)")
	must(t, s, "BEGIN")
	must(t, s, "INSERT INTO t VALUES (1, 'one')")
	must(t, s, "ROLLBACK")
	must(t, s, "BEGIN")
	must(t, s, "INSERT INTO t VALUES (2, 'two')")
	must(t, s, "COMMIT")
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte{0, 0, 0})
	f.Close()
	e, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	r := must(t, e.Session(), "SELECT * FROM t").(map[string]any)
	if len(r["rows"].([]Row)) != 1 {
		t.Fatal(r)
	}
}
func TestTransactionConflict(t *testing.T) {
	e, _ := openTest(t)
	defer e.Close()
	a, b := e.Session(), e.Session()
	must(t, a, "CREATE TABLE t (id INT PRIMARY KEY)")
	must(t, a, "BEGIN")
	must(t, b, "INSERT INTO t VALUES (1)")
	must(t, a, "INSERT INTO t VALUES (2)")
	if _, err := a.Exec("COMMIT"); err == nil {
		t.Fatal("expected conflict")
	}
}
func TestTreeSplitsAndRanges(t *testing.T) {
	tree := NewTree()
	for i := 999; i >= 0; i-- {
		tree.Insert(Value{Kind: "INT", Int: int64(i)}, int64(i))
	}
	if len(tree.Search("=", Value{Kind: "INT", Int: 500})) != 1 {
		t.Fatal("lookup")
	}
	if len(tree.Search(">=", Value{Kind: "INT", Int: 990})) != 10 {
		t.Fatal("range")
	}
	if len(tree.Search("<", Value{Kind: "INT", Int: 10})) != 10 {
		t.Fatal("range")
	}
}
func BenchmarkLookup(b *testing.B) {
	e, err := Open(filepath.Join(b.TempDir(), "bench.wal"))
	if err != nil {
		b.Fatal(err)
	}
	defer e.Close()
	s := e.Session()
	for _, q := range []string{"CREATE TABLE t (id INT PRIMARY KEY, value TEXT)", "BEGIN"} {
		if _, err = s.Exec(q); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 10000; i++ {
		if _, err = s.Exec(fmt.Sprintf("INSERT INTO t VALUES (%d, 'value')", i)); err != nil {
			b.Fatal(err)
		}
	}
	if _, err = s.Exec("COMMIT"); err != nil {
		b.Fatal(err)
	}
	for _, scan := range []bool{false, true} {
		name := "indexed"
		if scan {
			name = "sequential"
		}
		b.Run(name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := selectSQL(e.state, "SELECT * FROM t WHERE id = 5000", scan); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
