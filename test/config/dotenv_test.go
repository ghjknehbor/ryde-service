package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ryde-service/internal/config"
)

// Variable names and values only these tests use, so they never collide with the service's own settings.
const (
	dotEnvFromFile = "RYDE_TEST_DOTENV_FROM_FILE"
	dotEnvKept     = "RYDE_TEST_DOTENV_KEPT"
	fileValue      = "from-file"
	secretMarker   = "s3cret-marker-value"
)

// writeDotEnv writes content to a .env file in a fresh temp directory and returns its path.
func writeDotEnv(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), config.DotEnvFile)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// unsetForTest removes name from the environment and restores its old state when the test ends.
func unsetForTest(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "") // registers the restore
	if err := os.Unsetenv(name); err != nil {
		t.Fatalf("unset %s: %v", name, err)
	}
}

func TestLoadDotEnv_SetsVariablesFromTheFile(t *testing.T) {
	unsetForTest(t, dotEnvFromFile)
	path := writeDotEnv(t, dotEnvFromFile+"="+fileValue+"\n")

	loaded, err := config.LoadDotEnv(path)

	if err != nil || !loaded {
		t.Fatalf("LoadDotEnv() = %v, %v; want true, nil", loaded, err)
	}
	if got := os.Getenv(dotEnvFromFile); got != fileValue {
		t.Errorf("%s = %q, want %q", dotEnvFromFile, got, fileValue)
	}
}

func TestLoadDotEnv_KeepsVariablesAlreadySet(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "non-empty value wins", value: "from-shell"},
		// An empty but set variable is also kept; config.Load then treats it as missing.
		{name: "empty value is kept", value: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(dotEnvKept, tt.value)
			path := writeDotEnv(t, dotEnvKept+"="+fileValue+"\n")

			if _, err := config.LoadDotEnv(path); err != nil {
				t.Fatalf("LoadDotEnv() error = %v", err)
			}

			if got := os.Getenv(dotEnvKept); got != tt.value {
				t.Errorf("%s = %q, want the value set before loading, %q", dotEnvKept, got, tt.value)
			}
		})
	}
}

func TestLoadDotEnv_MissingFileIsNotAnError(t *testing.T) {
	loaded, err := config.LoadDotEnv(filepath.Join(t.TempDir(), config.DotEnvFile))

	if err != nil || loaded {
		t.Errorf("LoadDotEnv() = %v, %v; want false, nil", loaded, err)
	}
}

func TestLoadDotEnv_UnreadableFileIsAnError(t *testing.T) {
	loaded, err := config.LoadDotEnv(t.TempDir()) // a directory exists but cannot be read as a file

	if err == nil || loaded {
		t.Errorf("LoadDotEnv() = %v, %v; want false and an error", loaded, err)
	}
}

// The parser's own errors quote file content; the returned error must never contain a value.
func TestLoadDotEnv_SyntaxErrorHidesFileContent(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "bad line above a secret", content: "NOT A VALID LINE\nJWT_SECRET=" + secretMarker + "\n"},
		{name: "unterminated quote", content: `JWT_SECRET="` + secretMarker + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeDotEnv(t, tt.content)

			loaded, err := config.LoadDotEnv(path)

			if loaded || !errors.Is(err, config.ErrDotEnvSyntax) {
				t.Fatalf("LoadDotEnv() = %v, %v; want false and ErrDotEnvSyntax", loaded, err)
			}
			if strings.Contains(err.Error(), secretMarker) {
				t.Errorf("error %q contains file content", err)
			}
		})
	}
}

func TestDotEnvAllowed(t *testing.T) {
	tests := []struct {
		ginMode string
		want    bool
	}{
		{ginMode: "", want: true},
		{ginMode: "debug", want: true},
		{ginMode: "test", want: true},
		{ginMode: "release", want: false},
	}
	for _, tt := range tests {
		t.Run("GIN_MODE="+tt.ginMode, func(t *testing.T) {
			t.Setenv("GIN_MODE", tt.ginMode)

			if got := config.DotEnvAllowed(); got != tt.want {
				t.Errorf("DotEnvAllowed() = %v, want %v", got, tt.want)
			}
		})
	}
}
