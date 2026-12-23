# Mini SQL Database Engine

A small Go relational database with a SQL command line, B+ tree indexes and a durable write-ahead log. The implementation uses only the Go standard library.

## Run

Install Go 1.22 or later, then run

```bash
go test -v ./...
go run . -db demo.wal -e "CREATE TABLE books (id INT PRIMARY KEY, title TEXT); INSERT INTO books VALUES (1, 'Dune'); SELECT * FROM books WHERE id = 1;"
go run . -db demo.wal
```

The interactive mode accepts semicolon-terminated statements. Reopening the same WAL restores committed data. Use a new database path when repeating the example.

## Supported SQL

```sql
CREATE TABLE books (id INT PRIMARY KEY, title TEXT, copies INT);
CREATE INDEX copies_idx ON books (copies);
BEGIN;
INSERT INTO books VALUES (1, 'Dune', 4);
INSERT INTO books VALUES (2, 'Kindred', 2);
COMMIT;
SELECT id, title FROM books WHERE copies >= 3;
EXPLAIN SELECT * FROM books WHERE id = 1;
UPDATE books SET copies = 5 WHERE id = 1;
DELETE FROM books WHERE id = 2;
```

The subset supports INT and TEXT, one primary key, single-column indexes, one comparison in WHERE, and SELECT, INSERT, UPDATE and DELETE. Transactions also support ROLLBACK. Text literals use single quotes and doubled quotes for an embedded apostrophe.

## Storage and transactions

- B+ tree internal nodes split as keys are added. Linked leaves support range scans and duplicate secondary values.
- Committed SQL statements are written as a length-prefixed, checksummed WAL frame and synced before the new state becomes visible.
- Recovery replays complete frames, truncates an incomplete tail and reports checksum corruption.
- Transactions work on a snapshot and reject commits if another session committed since the snapshot.
- Indexes live in memory and are rebuilt during replay. UPDATE and DELETE rebuild affected table indexes. The WAL is the durable storage format.

## Benchmark

```bash
go test -run '^$' -bench BenchmarkLookup -benchtime=100x -benchmem
```

The benchmark loads 10,000 rows in one transaction and compares the same primary-key lookup with an index and with a forced sequential scan. Setup is outside the timed subbenchmarks.

## Scope

This is a single-process learning database. Open each WAL from one process only. It does not implement joins, NULL, query planning beyond index selection, page-based storage, WAL compaction or multi-process coordination. Large snapshots and replay can be expensive.
