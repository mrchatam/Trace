package store

import "testing"

func TestMatchPathGlob(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"auth/**", "auth/session.go", true},
		{"auth/**", "auth/deep/nested/x.go", true},
		{"auth/**", "auth", true},
		{"auth/**", "billing/x.go", false},
		{"app/**/signup*", "app/admin/signup/page.tsx", true},
		{"app/**/signup*", "app/signup.tsx", true},
		{"app/**/signup*", "app/login/page.tsx", false},
		{"app/**/login*", "app/(admin)/login/page.tsx", true},
		{"*.go", "internal/store/decisions.go", true},
		{"*.go", "README.md", false},
		{"src/*.ts", "src/a/b.ts", false},
		{"src/*.ts", "src/a.ts", true},
		{"**/*.sql", "internal/store/schema/030.sql", true},
		{"./auth/**", "./auth/x.go", true},
		{"auth/", "auth/x.go", true},
		{"", "auth/x.go", false},
		{"auth/**", "", false},
	}
	for _, c := range cases {
		if got := MatchPathGlob(c.pattern, c.path); got != c.want {
			t.Errorf("MatchPathGlob(%q,%q)=%v want %v", c.pattern, c.path, got, c.want)
		}
	}
}
