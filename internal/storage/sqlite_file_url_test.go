package storage

import "testing"

func TestSQLiteFileURLKeepsDriveInPath(t *testing.T) {
	for path, want := range map[string]string{
		"/srv/kuldeep/data/kuldeep.db":   "file:///srv/kuldeep/data/kuldeep.db",
		"C:/dev/kuldeep/data/kuldeep.db": "file:///C:/dev/kuldeep/data/kuldeep.db",
	} {
		uri := sqliteFileURL(path)
		if got := uri.String(); got != want {
			t.Errorf("sqliteFileURL(%q) = %q, want %q", path, got, want)
		}
	}
}
