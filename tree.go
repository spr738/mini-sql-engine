package main

import "sort"

// Value is a typed SQL scalar. This engine supports integers and text.
type Value struct {
	Kind string `json:"kind"`
	Int  int64  `json:"int,omitempty"`
	Text string `json:"text,omitempty"`
}

func compare(a, b Value) int {
	if a.Kind != b.Kind {
		if a.Kind < b.Kind {
			return -1
		}
		return 1
	}
	if a.Kind == "INT" {
		if a.Int < b.Int {
			return -1
		}
		if a.Int > b.Int {
			return 1
		}
		return 0
	}
	if a.Text < b.Text {
		return -1
	}
	if a.Text > b.Text {
		return 1
	}
	return 0
}

// Internal separators are the smallest key of the child on their right.
// Leaves carry lists of row IDs for duplicate secondary-index values.
const maxKeys = 15

type node struct {
	leaf     bool
	keys     []Value
	ids      [][]int64
	children []*node
	next     *node
}
type Tree struct{ root *node }

func NewTree() *Tree { return &Tree{root: &node{leaf: true}} }
func lower(keys []Value, v Value) int {
	return sort.Search(len(keys), func(i int) bool { return compare(keys[i], v) >= 0 })
}
func childIndex(keys []Value, v Value) int {
	return sort.Search(len(keys), func(i int) bool { return compare(keys[i], v) > 0 })
}
func insertValue(a []Value, i int, v Value) []Value {
	a = append(a, Value{})
	copy(a[i+1:], a[i:])
	a[i] = v
	return a
}
func (t *Tree) Insert(v Value, id int64) {
	sep, right := insertNode(t.root, v, id)
	if right != nil {
		t.root = &node{keys: []Value{sep}, children: []*node{t.root, right}}
	}
}
func insertNode(n *node, v Value, id int64) (Value, *node) {
	if n.leaf {
		i := lower(n.keys, v)
		if i < len(n.keys) && compare(n.keys[i], v) == 0 {
			n.ids[i] = append(n.ids[i], id)
			return Value{}, nil
		}
		n.keys = insertValue(n.keys, i, v)
		n.ids = append(n.ids, nil)
		copy(n.ids[i+1:], n.ids[i:])
		n.ids[i] = []int64{id}
		if len(n.keys) <= maxKeys {
			return Value{}, nil
		}
		mid := len(n.keys) / 2
		r := &node{leaf: true, keys: append([]Value(nil), n.keys[mid:]...),
			ids: append([][]int64(nil), n.ids[mid:]...), next: n.next}
		n.keys, n.ids, n.next = n.keys[:mid], n.ids[:mid], r
		return r.keys[0], r
	}
	i := childIndex(n.keys, v)
	sep, right := insertNode(n.children[i], v, id)
	if right == nil {
		return Value{}, nil
	}
	n.keys = insertValue(n.keys, i, sep)
	n.children = append(n.children, nil)
	copy(n.children[i+2:], n.children[i+1:])
	n.children[i+1] = right
	if len(n.keys) <= maxKeys {
		return Value{}, nil
	}
	mid := len(n.keys) / 2
	promote := n.keys[mid]
	r := &node{keys: append([]Value(nil), n.keys[mid+1:]...), children: append([]*node(nil), n.children[mid+1:]...)}
	n.keys, n.children = n.keys[:mid], n.children[:mid+1]
	return promote, r
}
func (t *Tree) Search(op string, v Value) []int64 {
	n := t.root
	if op == "=" || op == ">" || op == ">=" {
		for !n.leaf {
			n = n.children[childIndex(n.keys, v)]
		}
	} else {
		for !n.leaf {
			n = n.children[0]
		}
	}
	var out []int64
	for ; n != nil; n = n.next {
		for i, key := range n.keys {
			c := compare(key, v)
			match := (op == "=" && c == 0) || (op == "<" && c < 0) ||
				(op == "<=" && c <= 0) || (op == ">" && c > 0) || (op == ">=" && c >= 0)
			if match {
				out = append(out, n.ids[i]...)
			}
			if (op == "=" && c > 0) || (op == "<" && c >= 0) || (op == "<=" && c > 0) {
				return out
			}
		}
	}
	return out
}
