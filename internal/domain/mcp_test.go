package domain

import "testing"

func TestMCPDefinitionValidation(t *testing.T) {
	good := MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "oauth"}
	if e := good.Validate(false); e != nil {
		t.Fatal(e)
	}
	for _, u := range []string{"http://example.com/mcp", "https://secret@example.com/mcp", "https://example.com/?token=secret"} {
		d := good
		d.URL = u
		if d.Validate(false) == nil {
			t.Fatal("unsafe URL accepted")
		}
	}
	d := good
	d.Name = "myco"
	if d.Validate(false) == nil {
		t.Fatal("reserved name")
	}
	b := false
	d = MCPDefinition{Name: "tracker", Enabled: &b}
	if e := d.Validate(true); e != nil {
		t.Fatal(e)
	}
	if d.Validate(false) == nil {
		t.Fatal("workspace switch accepted")
	}
	d.URL = "https://example.com"
	if d.Validate(true) == nil {
		t.Fatal("partial definition accepted")
	}
}
