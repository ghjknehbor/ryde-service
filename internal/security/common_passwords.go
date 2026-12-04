package security

import (
	_ "embed"
	"strings"
)

// commonPasswordsFile holds the entries of 8 or more characters from SecLists
// "Passwords/Common-Credentials/10k-most-common.txt" (MIT licence), lower-cased and sorted.
// Shorter entries are left out because the minimum length rule already rejects them.
//
//go:embed common_passwords.txt
var commonPasswordsFile string

var commonPasswords = buildCommonPasswordSet(commonPasswordsFile)

func buildCommonPasswordSet(file string) map[string]struct{} {
	lines := strings.Split(file, "\n")
	set := make(map[string]struct{}, len(lines))
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			set[line] = struct{}{}
		}
	}
	return set
}

// IsCommonPassword reports whether password is on the common-password list, ignoring case.
func IsCommonPassword(password string) bool {
	_, found := commonPasswords[strings.ToLower(password)]
	return found
}
