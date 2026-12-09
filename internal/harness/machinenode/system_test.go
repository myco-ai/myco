package machinenode

import "testing"

func TestParseSystem(t *testing.T) {
	rel := "NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\nID=ubuntu\nID_LIKE=debian\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n# comment\n"
	s := parseSystem(rel, "5.15.153.1-microsoft-standard-WSL2\n", false)
	if s == nil || s.ID != "ubuntu" || s.IDLike != "debian" || s.Name != "Ubuntu 24.04.1 LTS" || s.Version != "24.04" || !s.WSL {
		t.Fatalf("got %+v", s)
	}
	s = parseSystem("ID='arch'\nNAME=Arch Linux\n", "6.9.1-arch1-1", false)
	if s == nil || s.ID != "arch" || s.Name != "Arch Linux" || s.WSL {
		t.Fatalf("got %+v", s)
	}
	if s := parseSystem("", "", false); s != nil {
		t.Fatalf("empty: got %+v", s)
	}
	if s := parseSystem("", "", true); s == nil || !s.WSL {
		t.Fatalf("wsl env: got %+v", s)
	}
}
