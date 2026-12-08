//go:build unix

package platform

import (
	"os"
	"strconv"
	"strings"
)

// GetDefaultShell returns the user's shell: the passwd entry for the
// effective uid, then a $SHELL that is a file, then /bin/sh.
func GetDefaultShell() string {
	inherited := os.Getenv("SHELL")
	if strings.TrimSpace(inherited) == "" || !IsFile(inherited) {
		inherited = ""
	}
	account := ""
	if passwd, err := os.ReadFile("/etc/passwd"); err == nil {
		account = shellFromPasswd(string(passwd), os.Geteuid())
	}
	return selectDefaultShell(inherited, account)
}

// shellFromPasswd returns the login shell of uid in an /etc/passwd file, or
// "" when uid is missing or has no shell.
func shellFromPasswd(contents string, uid int) string {
	for _, line := range strings.Split(contents, "\n") {
		fields := strings.Split(line, ":")
		if len(fields) < 7 {
			continue
		}
		if id, err := strconv.ParseUint(fields[2], 10, 32); err != nil || int(id) != uid {
			continue
		}
		if shell := strings.TrimSpace(fields[6]); shell != "" {
			return shell
		}
	}
	return ""
}

func selectDefaultShell(inherited, account string) string {
	switch {
	case account != "":
		return account
	case inherited != "":
		return inherited
	default:
		return "/bin/sh"
	}
}
