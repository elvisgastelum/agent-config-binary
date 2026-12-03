package version

import "testing"

func mustParse(t *testing.T, s string) Semver {
	t.Helper()
	v, err := Parse(s)
	if err != nil {
		t.Fatalf("Parse(%q): %v", s, err)
	}
	return v
}

func checkChain(t *testing.T, chain []string) {
	t.Helper()
	for i := 0; i+1 < len(chain); i++ {
		lo, hi := chain[i], chain[i+1]
		t.Run(lo+"<"+hi, func(t *testing.T) {
			a, b := mustParse(t, lo), mustParse(t, hi)
			if got := Compare(a, b); got != -1 {
				t.Errorf("Compare(%s,%s) = %d, want -1", lo, hi, got)
			}
			if got := Compare(b, a); got != 1 {
				t.Errorf("Compare(%s,%s) = %d, want 1", hi, lo, got)
			}
		})
	}
}

func TestCompareChain(t *testing.T) {
	checkChain(t, []string{"0.26.3", "0.30.0-0", "0.30.0-alpha.1", "0.30.0-beta.1", "0.30.0"})
}

func TestCompareSpecChain(t *testing.T) {
	checkChain(t, []string{
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta",
		"1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0",
	})
}

func TestCompareEqual(t *testing.T) {
	tests := []struct{ a, b string }{
		{"1.2.3", "1.2.3"},
		{"1.2.3+a", "1.2.3+b"},
		{"1.2.3-rc.1+x", "1.2.3-rc.1"},
		{"v1.2.3", "1.2.3"},
	}
	for _, tt := range tests {
		t.Run(tt.a+"="+tt.b, func(t *testing.T) {
			if got := Compare(mustParse(t, tt.a), mustParse(t, tt.b)); got != 0 {
				t.Errorf("got %d, want 0", got)
			}
		})
	}
}

func TestParseValid(t *testing.T) {
	tests := []struct{ in, want string }{
		{"1.2.3", "1.2.3"},
		{"v1.2.3", "1.2.3"},
		{"1.2.3-alpha.1+build.5", "1.2.3-alpha.1+build.5"},
		{"0.30.0-0", "0.30.0-0"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := mustParse(t, tt.in).String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseInvalid(t *testing.T) {
	for _, in := range []string{"", "1", "1.2", "01.2.3", "1.2.3-", "1.2.3-01", "1.2.3-a..b", "x.y.z"} {
		t.Run(in, func(t *testing.T) {
			if _, err := Parse(in); err == nil {
				t.Errorf("Parse(%q) succeeded, want error", in)
			}
		})
	}
}

func TestIsTSEra(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"0.26.3", true},
		{"0.30.0-0", false},
		{"0.30.0-alpha.1", false},
		{"0.30.0", false},
		{"1.0.0", false},
		{"garbage", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := IsTSEra(tt.in); got != tt.want {
				t.Errorf("IsTSEra(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestIsNewer(t *testing.T) {
	tests := []struct {
		v, than string
		want    bool
	}{
		{"0.30.0", "0.26.3", true},
		{"0.26.3", "0.30.0", false},
		{"1.0.0", "1.0.0", false},
		{"1.0.0", "1.0.0-rc.1", true},
		{"1.0.0-rc.1", "1.0.0", false},
		{"v1.2.4", "1.2.3", true},
		{"bad", "1.0.0", false},
		{"1.0.0", "bad", false},
	}
	for _, tt := range tests {
		t.Run(tt.v+">"+tt.than, func(t *testing.T) {
			if got := IsNewer(tt.v, tt.than); got != tt.want {
				t.Errorf("IsNewer(%q,%q) = %v, want %v", tt.v, tt.than, got, tt.want)
			}
		})
	}
}

func TestDefaultVersionParses(t *testing.T) {
	if _, err := Parse(Version); err != nil {
		t.Fatalf("default Version %q does not parse: %v", Version, err)
	}
	if String() != Version {
		t.Errorf("String() = %q, want %q", String(), Version)
	}
}
