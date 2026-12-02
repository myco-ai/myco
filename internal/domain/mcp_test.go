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

func TestMCPOAuthClientDefinitionValidation(t *testing.T) {
	d := MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "oauth", ClientID: "public-client", ClientIDRequired: true, ClientSecretRequired: true, OAuthScopes: []string{"search:read.public"}, OAuthRedirectURI: "http://localhost:17643/oauth/callback"}
	if err := d.Validate(false); err != nil {
		t.Fatal(err)
	}
	for _, uri := range []string{"http://example.com:17643/oauth/callback", "http://localhost:0/oauth/callback", "http://localhost:99999/oauth/callback", "http://user@localhost:123/oauth/callback", "http://localhost:123/oauth/callback?token=x", "http://localhost/oauth/callback", "https://localhost:123/oauth/callback"} {
		x := d
		x.OAuthRedirectURI = uri
		if x.Validate(false) == nil {
			t.Fatal("unsafe callback accepted")
		}
	}
	x := d
	x.Auth = "none"
	if x.Validate(false) == nil {
		t.Fatal("OAuth parameters accepted without OAuth")
	}
	x = d
	x.OAuthScopes = []string{"read write"}
	if x.Validate(false) == nil {
		t.Fatal("ambiguous scope accepted")
	}
	off := false
	if (MCPDefinition{Name: "tracker", Enabled: &off, ClientSecretRequired: true}).Validate(true) == nil {
		t.Fatal("OAuth fields in toggle accepted")
	}
}
