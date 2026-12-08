package platform

import "testing"

func TestMakeBatCommandLineQuotesCmdMetacharacters(t *testing.T) {
	got, err := makeBatCommandLine(`C:\Program Files\nodejs\npm.cmd`, []string{"install", "pkg@1.0.0&calc", `C:\app data\`, "", `say "hi"`})
	if err != nil {
		t.Fatal(err)
	}
	want := `cmd.exe /e:ON /v:OFF /d /c ""C:\Program Files\nodejs\npm.cmd" install "pkg@1.0.0&calc" "C:\app data\\" "" "say ""hi""""`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestMakeBatCommandLineStopsVariableExpansion(t *testing.T) {
	got, err := makeBatCommandLine(`C:\n\npm.cmd`, []string{"%PATH%"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `cmd.exe /e:ON /v:OFF /d /c ""C:\n\npm.cmd" "%%cd:~,%PATH%%cd:~,%""`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestMakeBatCommandLineRejectsNewlinesAndBadScripts(t *testing.T) {
	if _, err := makeBatCommandLine(`C:\n\npm.cmd`, []string{"line1\nline2"}); err != errBatchArgs {
		t.Fatalf("newline: err = %v", err)
	}
	if _, err := makeBatCommandLine(`C:\n\"npm.cmd`, nil); err == nil {
		t.Fatal("quote in script must fail")
	}
}
