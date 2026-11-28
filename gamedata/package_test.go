package gamedata

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const testSchema = `{"tables":[{"name":"Items","key":"ID","fields":[{"name":"ID","type":"int64","min":1},{"name":"Name","type":"string","required":true}]},{"name":"Offers","key":"ID","fields":[{"name":"ID","type":"int64","min":1},{"name":"ItemID","type":"int64","ref":"Items"},{"name":"Price","type":"int64","min":0}]}]}`

func testRows() map[string][]Row {
	return map[string][]Row{"Items": {{"ID": json.RawMessage(`9007199254740993`), "Name": json.RawMessage(`"大整数道具"`)}}, "Offers": {{"ID": json.RawMessage(`1`), "ItemID": json.RawMessage(`9007199254740993`), "Price": json.RawMessage(`10`)}}}
}
func TestPackageValidation(t *testing.T) {
	schema, err := DecodeSchema([]byte(testSchema))
	if err != nil {
		t.Fatal(err)
	}
	data, err := Build(schema, testRows())
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Parse(schema, data)
	if err != nil {
		t.Fatal(err)
	}
	if string(pkg.Tables["Items"][0]["ID"]) != "9007199254740993" {
		t.Fatal("integer precision lost")
	}
	again, err := Build(schema, testRows())
	if err != nil || !bytes.Equal(data, again) {
		t.Fatal("unstable build", err)
	}
	for _, tt := range []struct {
		name   string
		mutate func(map[string][]Row)
	}{
		{"reference", func(r map[string][]Row) { r["Offers"][0]["ItemID"] = json.RawMessage(`8`) }},
		{"duplicate", func(r map[string][]Row) { r["Items"] = append(r["Items"], r["Items"][0]) }},
		{"range", func(r map[string][]Row) { r["Offers"][0]["Price"] = json.RawMessage(`-1`) }},
		{"missing table", func(r map[string][]Row) { delete(r, "Offers") }},
		{"missing field", func(r map[string][]Row) { delete(r["Offers"][0], "Price") }},
		{"unknown field", func(r map[string][]Row) { r["Items"][0]["Extra"] = json.RawMessage(`1`) }},
		{"null", func(r map[string][]Row) { r["Items"][0]["Name"] = json.RawMessage(`null`) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rows := testRows()
			tt.mutate(rows)
			if _, err := Build(schema, rows); err == nil {
				t.Fatal("invalid data accepted")
			}
		})
	}
	if _, err := Parse(schema, bytes.Replace(data, []byte(`"Price":10`), []byte(`"Price":11`), 1)); err == nil {
		t.Fatal("tampered package accepted")
	}
	if _, err := DecodeSchema([]byte(strings.Replace(testSchema, `"name":"Items"`, `"name":"../Items"`, 1))); err == nil {
		t.Fatal("invalid name accepted")
	}
	if _, err := DecodeSchema([]byte(`{"tables":[],"tables":[]}`)); err == nil {
		t.Fatal("duplicate JSON key accepted")
	}
}

func TestRejectJSONFieldCaseAliases(t *testing.T) {
	aliased := strings.Replace(testSchema, `"min":1`, `"min":999,"Min":1`, 1)
	if _, err := DecodeSchema([]byte(aliased)); err == nil {
		t.Fatal("case alias silently replaced constraint")
	}
	schema, err := DecodeSchema([]byte(testSchema))
	if err != nil {
		t.Fatal(err)
	}
	data, err := Build(schema, testRows())
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`"format":1`), []byte(`"format":2,"Format":1`), 1)
	if _, err := Parse(schema, data); err == nil {
		t.Fatal("case alias silently replaced package field")
	}
}
