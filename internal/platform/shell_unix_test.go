//go:build unix

package platform

import "testing"

func TestPrefersAccountShellOverLauncherShell(t *testing.T) {
	if got := selectDefaultShell("/bin/sh", "/bin/bash"); got != "/bin/bash" {
		t.Fatalf("got %q", got)
	}
	if got := selectDefaultShell("", ""); got != "/bin/sh" {
		t.Fatalf("got %q", got)
	}
}

func TestFindsShellForUIDInPasswd(t *testing.T) {
	passwd := "root:x:0:0:root:/root:/bin/bash\njean:x:1001:1001::/home/jean:/bin/zsh\n"
	if got := shellFromPasswd(passwd, 1001); got != "/bin/zsh" {
		t.Fatalf("got %q", got)
	}
}

func TestIgnoresMissingOrEmptyShells(t *testing.T) {
	if got := shellFromPasswd("jean:x:1001:1001::/home/jean:\n", 1001); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := shellFromPasswd("root:x:0:0:root:/root:/bin/bash\n", 1001); got != "" {
		t.Fatalf("got %q", got)
	}
}
