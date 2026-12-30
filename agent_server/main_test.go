package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRestartIdentity(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agent.db")
	db, cert, key, err := initDB(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO accounts VALUES('opaque','verifier',0)"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, again, key2, err := initDB(p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if key == "" || key2 != key || !bytes.Equal(cert.Certificate[0], again.Certificate[0]) {
		t.Fatal("identity changed after restart")
	}
	var v string
	if err = db.QueryRow("SELECT verifier FROM accounts WHERE id='opaque'").Scan(&v); err != nil || v != "verifier" {
		t.Fatal("account lost")
	}
	if f, e := os.Stat(p); e != nil || f.Size() == 0 {
		t.Fatal("missing database")
	}
}
func TestNoTurnByDefault(t *testing.T) {
	s := server{}
	if s.ice() != nil {
		t.Fatal("unexpected third party server")
	}
}
