package pdf

import (
	"errors"
	"os"
	"testing"
)

func TestLoadUsesStatelessConfiguration(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "APPDATA"} {
		t.Setenv(key, home)
	}
	data, err := os.ReadFile("testdata/fixtures/encrypted-secret123.pdf")
	if err != nil {
		t.Fatal(err)
	}
	for _, password := range []string{"", "wrong"} {
		if _, err := load(t.Context(), data, password); !errors.Is(err, ErrEncrypted) {
			t.Fatalf("invalid password error = %v, want ErrEncrypted", err)
		}
	}
	if _, err := load(t.Context(), data, "secret123"); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("unexpected state in user directory: %v, %v", files, err)
	}
}
