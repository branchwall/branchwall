package buildinfo

import "testing"

func TestChecksumsVersion(t *testing.T) {
	sums := "0123  branchwall-agent_linux_amd64\n"
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"# version: v0.5.0\n" + sums, "v0.5.0", true},
		{sums + "# version: v0.5.0-rc.1\r\n", "v0.5.0-rc.1", true},
		{sums, "", false},
		{"# version: v0.5.0\n# version: v0.4.0\n" + sums, "", false},
		{"# version: \n" + sums, "", false},
		{"# version: v0.5.0 extra\n" + sums, "", false},
		{"version: v0.5.0\n" + sums, "", false},
		{"#version: v0.5.0\n" + sums, "", false},
	}
	for _, c := range cases {
		got, ok := ChecksumsVersion([]byte(c.in))
		if got != c.want || ok != c.ok {
			t.Errorf("%q: %q %v, want %q %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestCompareSemver(t *testing.T) {
	// semver.org's own ordering example, then ours.
	order := []string{
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "v1.0.1-rc.1", "v1.0.1", "v1.2.0", "v1.10.0", "v2.0.0",
	}
	for i := range order {
		for j := range order {
			c, ok := CompareSemver(order[i], order[j])
			want := compareInt(i, j)
			if !ok || c != want {
				t.Errorf("CompareSemver(%s, %s) = %d %v, want %d", order[i], order[j], c, ok, want)
			}
		}
	}
	for _, c := range []struct {
		a, b string
		cmp  int
	}{
		{"v0.5.0", "0.5.0", 0},
		{"v0.5.0+build.1", "v0.5.0", 0},
		{"v0.4.1-3-gabc1234-dirty", "v0.4.1", -1}, // git describe: a pre-release of the tag
	} {
		if got, ok := CompareSemver(c.a, c.b); !ok || got != c.cmp {
			t.Errorf("CompareSemver(%s, %s) = %d %v, want %d", c.a, c.b, got, ok, c.cmp)
		}
	}
	for _, bad := range []string{"dev", "", "abc1234", "v1.2", "v1.2.3.4", "v01.2.3", "v1.2.3-", "v1.2.3-01", "v1.2.3-a..b", "v1.2.3+", "v1.2.3-a_b"} {
		if _, ok := CompareSemver(bad, "v1.0.0"); ok {
			t.Errorf("%q ordered", bad)
		}
	}
}
