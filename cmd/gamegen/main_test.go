package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateCheckAndRejectWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	if err := os.Mkdir(source, 0755); err != nil {
		t.Fatal(err)
	}
	schema := filepath.Join(dir, "schema.json")
	if err := os.WriteFile(schema, []byte(`{"tables":[{"name":"Things","key":"ID","fields":[{"name":"ID","type":"int64"}]}]}`), 0644); err != nil {
		t.Fatal(err)
	}
	csv := filepath.Join(source, "Things.csv")
	if err := os.WriteFile(csv, []byte("ID\n1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	dist := filepath.Join(dir, "package.json")
	args := []string{"-schema", schema, "-source", source, "-out", out, "-dist", dist}
	if err := run(args, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := run(append(args, "-check"), io.Discard); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(dist)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(csv, []byte("ID\n2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := run(append(args, "-check"), io.Discard); err == nil {
		t.Fatal("stale output accepted")
	}
	if err := os.WriteFile(csv, []byte("ID\nwrong\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := run(args, io.Discard); err == nil {
		t.Fatal("invalid CSV accepted")
	}
	after, _ := os.ReadFile(dist)
	if !bytes.Equal(before, after) {
		t.Fatal("failed generation overwrote published package")
	}
}
