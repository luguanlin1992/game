package modelgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func source(t *testing.T, text string) string {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "profile.go"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return d
}
func TestGoEntitiesAndAdditiveMigrations(t *testing.T) {
	d := source(t, "package models\n//entity:player table=player_profiles\ntype Profile struct { Nickname string `json:\"nickname\"`; Level int64 `json:\"level\"`; Flags map[string]bool `json:\"flags\" db:\"jsonb\"` }")
	pkg, models, err := ParseEntities(d)
	if err != nil {
		t.Fatal(err)
	}
	code, err := GenerateEntities(pkg, models)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "Register[Profile]") {
		t.Fatal("missing registration")
	}
	sql, err := EntityMigration(nil, models)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`CREATE TABLE "player_profiles"`, `player_id bigint NOT NULL`, `"nickname" text NOT NULL DEFAULT ''`, `"level" bigint NOT NULL DEFAULT 0`, `"flags" jsonb NOT NULL DEFAULT 'null'::jsonb`} {
		if !strings.Contains(sql, part) {
			t.Fatalf("missing %s in %s", part, sql)
		}
	}
	old := append([]EntityModel(nil), models...)
	old[0].Schema.Fields = nil
	for _, f := range models[0].Schema.Fields {
		if f.Column != "flags" {
			old[0].Schema.Fields = append(old[0].Schema.Fields, f)
		}
	}
	sql, err = EntityMigration(old, models)
	if err != nil || !strings.Contains(sql, `ADD COLUMN "flags"`) || strings.Contains(sql, "CREATE TABLE") {
		t.Fatal(sql, err)
	}
	if _, err := EntityMigration(models, old); err == nil {
		t.Fatal("silent field removal")
	}
	old[0].Schema.Fields[0].Type = "boolean"
	if _, err := EntityMigration(models, old); err == nil {
		t.Fatal("silent type change")
	}
}
func TestRejectInvalidGoEntities(t *testing.T) {
	for _, body := range []string{
		"//entity:player table=x;drop\ntype Profile struct { Level int64 `json:\"level\"` }",
		"//entity:player table=profiles\ntype Profile struct { Items map[string]int64 `json:\"items\"` }",
		"//entity:player table=profiles\ntype Profile struct { Level int64 `json:\"player_id\"` }",
		"//entity:player table=profiles\ntype Profile struct { Level int64 `json:\"level,omitempty\"` }",
		"//entity:player table=profiles\ntype Profile struct { Level uint64 `json:\"level\"` }",
	} {
		if _, _, err := ParseEntities(source(t, "package models\n"+body)); err == nil {
			t.Fatal("accepted", body)
		}
	}
}
