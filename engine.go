package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"sync"
)

type Row map[string]Value
type Table struct {
	Columns []string
	Types   map[string]string
	Primary string
	Rows    map[int64]Row
	Next    int64
	Indexes map[string]*Tree
}
type State map[string]*Table

func (s State) clone() State {
	out := State{}
	for name, t := range s {
		n := &Table{Columns: append([]string(nil), t.Columns...), Types: map[string]string{},
			Primary: t.Primary, Rows: map[int64]Row{}, Next: t.Next, Indexes: map[string]*Tree{}}
		for k, v := range t.Types {
			n.Types[k] = v
		}
		for id, row := range t.Rows {
			r := Row{}
			for k, v := range row {
				r[k] = v
			}
			n.Rows[id] = r
		}
		for col := range t.Indexes {
			n.Indexes[col] = NewTree()
		}
		for id, row := range n.Rows {
			for col, idx := range n.Indexes {
				idx.Insert(row[col], id)
			}
		}
		out[name] = n
	}
	return out
}

// Engine owns a single WAL file. One process must own each database file.
type Engine struct {
	mu      sync.Mutex
	file    *os.File
	state   State
	version uint64
	failed  bool
}

func Open(path string) (*Engine, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	e := &Engine{file: f, state: State{}}
	if err = e.recover(); err != nil {
		f.Close()
		return nil, err
	}
	return e, nil
}
func (e *Engine) recover() error {
	var offset int64
	for {
		var header [8]byte
		_, err := io.ReadFull(e.file, header[:])
		if err == io.EOF {
			break
		}
		if err == io.ErrUnexpectedEOF {
			if err = e.file.Truncate(offset); err != nil {
				return err
			}
			break
		}
		if err != nil {
			return err
		}
		size := binary.BigEndian.Uint32(header[:4])
		if size > 64<<20 || size == 0 {
			return fmt.Errorf("invalid WAL frame at %d", offset)
		}
		payload := make([]byte, size)
		if _, err = io.ReadFull(e.file, payload); err == io.EOF || err == io.ErrUnexpectedEOF {
			if err = e.file.Truncate(offset); err != nil {
				return err
			}
			break
		} else if err != nil {
			return err
		}
		if crc32.ChecksumIEEE(payload) != binary.BigEndian.Uint32(header[4:]) {
			return fmt.Errorf("WAL checksum mismatch at %d", offset)
		}
		var statements []string
		if err = json.Unmarshal(payload, &statements); err != nil {
			return err
		}
		for _, sql := range statements {
			if _, err = apply(e.state, sql); err != nil {
				return fmt.Errorf("replay: %w", err)
			}
		}
		e.version++
		offset += int64(8 + size)
	}
	_, err := e.file.Seek(0, io.SeekEnd)
	return err
}
func (e *Engine) persist(statements []string, state State) error {
	if e.failed {
		return errors.New("WAL failed; reopen database")
	}
	payload, err := json.Marshal(statements)
	if err != nil {
		return err
	}
	if len(payload) > 64<<20 {
		return errors.New("transaction exceeds WAL frame limit")
	}
	frame := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(payload)))
	binary.BigEndian.PutUint32(frame[4:8], crc32.ChecksumIEEE(payload))
	copy(frame[8:], payload)
	if _, err = e.file.Write(frame); err == nil {
		err = e.file.Sync()
	}
	if err != nil {
		e.failed = true
		return err
	}
	e.state = state
	e.version++
	return nil
}
func (e *Engine) Close() error { e.mu.Lock(); defer e.mu.Unlock(); return e.file.Close() }

type Session struct {
	db         *Engine
	tx         State
	base       uint64
	statements []string
}

func (e *Engine) Session() *Session { return &Session{db: e} }
func (s *Session) Exec(sql string) (any, error) {
	e := s.db
	e.mu.Lock()
	defer e.mu.Unlock()
	switch normalizeCommand(sql) {
	case "BEGIN":
		if s.tx != nil {
			return nil, errors.New("transaction already open")
		}
		s.tx = e.state.clone()
		s.base = e.version
		s.statements = nil
		return "BEGIN", nil
	case "ROLLBACK":
		if s.tx == nil {
			return nil, errors.New("no transaction")
		}
		s.tx = nil
		s.statements = nil
		return "ROLLBACK", nil
	case "COMMIT":
		if s.tx == nil {
			return nil, errors.New("no transaction")
		}
		if s.base != e.version {
			s.tx = nil
			s.statements = nil
			return nil, errors.New("transaction conflict")
		}
		if len(s.statements) > 0 {
			if err := e.persist(s.statements, s.tx); err != nil {
				return nil, err
			}
		}
		s.tx = nil
		s.statements = nil
		return "COMMIT", nil
	}
	if isSelect(sql) {
		state := e.state
		if s.tx != nil {
			state = s.tx
		}
		return selectSQL(state, sql, false)
	}
	if s.tx != nil {
		result, err := apply(s.tx, sql)
		if err == nil {
			s.statements = append(s.statements, sql)
		}
		return result, err
	}
	next := e.state.clone()
	result, err := apply(next, sql)
	if err != nil {
		return nil, err
	}
	if err = e.persist([]string{sql}, next); err != nil {
		return nil, err
	}
	return result, nil
}
