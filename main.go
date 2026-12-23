package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

// splitSQL preserves semicolons inside quoted text and SQL's doubled quotes.
func splitSQL(s string) ([]string, string) {
	var parts []string
	start := 0
	quoted := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			if quoted && i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			quoted = !quoted
		}
		if s[i] == ';' && !quoted {
			if q := strings.TrimSpace(s[start:i]); q != "" {
				parts = append(parts, q)
			}
			start = i + 1
		}
	}
	return parts, s[start:]
}
func main() {
	path := flag.String("db", "data.wal", "database WAL path")
	script := flag.String("e", "", "execute SQL statements and exit")
	flag.Parse()
	db, err := Open(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer db.Close()
	session := db.Session()
	failed := false
	run := func(q string) {
		result, err := session.Exec(q)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			failed = true
			return
		}
		b, _ := json.Marshal(result)
		fmt.Println(string(b))
	}
	if *script != "" {
		parts, tail := splitSQL(*script)
		for _, q := range parts {
			run(q)
		}
		if strings.TrimSpace(tail) != "" {
			run(tail)
		}
	} else {
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Buffer(make([]byte, 4096), 8<<20)
		pending := ""
		for scanner.Scan() {
			pending += scanner.Text() + "\n"
			parts, tail := splitSQL(pending)
			pending = tail
			for _, q := range parts {
				run(q)
			}
		}
		if strings.TrimSpace(pending) != "" {
			run(pending)
		}
		if scanner.Err() != nil {
			fmt.Fprintln(os.Stderr, scanner.Err())
			failed = true
		}
	}
	if failed {
		db.Close()
		os.Exit(1)
	}
}
