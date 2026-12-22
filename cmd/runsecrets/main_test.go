package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The test binary acts as runsecrets when this is set, so exec is tested for real.
const asTool = "RUNSECRETS_TEST_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(asTool) != "" {
		os.Unsetenv(asTool)
		main()
	}
	os.Exit(m.Run())
}

func runsecrets(t *testing.T, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append([]string{asTool + "=1", "PATH=" + os.Getenv("PATH")}, env...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

func write(t *testing.T, path, data string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunsCommandWithSecrets(t *testing.T) {
	dir := t.TempDir()
	first := write(t, filepath.Join(dir, "first"), "A=file\nB=one\n")
	second := write(t, filepath.Join(dir, "second"), "B=two words\n")

	out, stderr, code := runsecrets(t, []string{"A=image", "KEEP=yes"},
		"-f", first, "--file", second, "--", "sh", "-c", `echo "$A|$B|$KEEP|$1"; exit 7`, "sh", "-f")
	if want := "file|two words|yes|-f\n"; out != want || code != 7 || stderr != "" {
		t.Errorf("got %q, stderr %q, code %d; want %q, code 7", out, stderr, code, want)
	}
}

func TestKeepsPID(t *testing.T) {
	file := write(t, filepath.Join(t.TempDir(), "env"), "A=1")
	cmd := exec.Command(os.Args[0], "-f", file, "sh", "-c", "echo $$")
	cmd.Env = append(os.Environ(), asTool+"=1")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(out.String()), cmd.Process.Pid; got != strconv.Itoa(want) {
		t.Errorf("command ran as pid %s, runsecrets was %d", got, want)
	}
}

func TestDirectory(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "TOKEN"), "a\nb\n")
	write(t, filepath.Join(dir, ".hidden-file"), "x")
	if err := os.Mkdir(filepath.Join(dir, "sub-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("TOKEN", filepath.Join(dir, "LINK")); err != nil {
		t.Fatal(err)
	}
	out, stderr, code := runsecrets(t, []string{"RUNSECRETS_DIR=" + dir}, "sh", "-c", `printf %s "$TOKEN|$LINK"`)
	if out != "a\nb|a\nb" || code != 0 {
		t.Errorf("got %q, stderr %q, code %d", out, stderr, code)
	}

	write(t, filepath.Join(dir, "bad-name"), "hunter2")
	_, stderr, code = runsecrets(t, nil, "-d", dir, "true")
	if code != 125 || !strings.Contains(stderr, "bad-name") || strings.Contains(stderr, "hunter2") {
		t.Errorf("stderr %q, code %d", stderr, code)
	}
}

func TestCheckPrintsNamesOnly(t *testing.T) {
	file := write(t, filepath.Join(t.TempDir(), "env"), "B=hunter2\nA=hunter2\nB=hunter2\n")
	out, stderr, code := runsecrets(t, []string{"RUNSECRETS_FILE=" + file}, "--check")
	if out != "A\nB\n" || stderr != "" || code != 0 {
		t.Errorf("got %q, stderr %q, code %d", out, stderr, code)
	}
}

func TestFailures(t *testing.T) {
	dir := t.TempDir()
	good := write(t, filepath.Join(dir, "good"), "A=1")
	bad := write(t, filepath.Join(dir, "bad"), "hunter2")
	missing := filepath.Join(dir, "missing")
	notExecutable := write(t, filepath.Join(dir, "plain"), "x")

	huge := write(t, filepath.Join(dir, "huge"), "A="+strings.Repeat("x", 4<<20))

	// Codes are literal: they are documented, so changing one must fail here.
	tests := map[string]struct {
		args []string
		code int
		want string
	}{
		"no command":      {[]string{"-f", good}, 125, "no command given"},
		"unknown option":  {[]string{"--nope", "true"}, 125, "nope"},
		"missing file":    {[]string{"-f", missing, "true"}, 125, "is the secret mounted?"},
		"missing dir":     {[]string{"-d", missing, "true"}, 125, "is the secret mounted?"},
		"malformed file":  {[]string{"-f", bad, "true"}, 125, "line 1"},
		"good then bad":   {[]string{"-f", good, "-f", bad, "echo", "started"}, 125, "line 1"},
		"dir as file":     {[]string{"-f", dir, "true"}, 125, "host file does not exist"},
		"too large":       {[]string{"-f", huge, "true"}, 126, "kernel limit"},
		"unknown command": {[]string{"-f", good, "no-such-command"}, 127, "command not found"},
		"missing path":    {[]string{"-f", good, missing}, 127, "command not found"},
		"not executable":  {[]string{"-f", good, notExecutable}, 126, "permission denied"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, stderr, code := runsecrets(t, nil, tt.args...)
			if code != tt.code || !strings.Contains(stderr, tt.want) || out != "" {
				t.Errorf("stdout %q, stderr %q, code %d", out, stderr, code)
			}
			if strings.Contains(stderr, "hunter2") {
				t.Errorf("error shows file contents: %q", stderr)
			}
		})
	}
}

func TestSourceOrder(t *testing.T) {
	dir := t.TempDir()
	file := write(t, filepath.Join(dir, "file"), "A=file")
	other := write(t, filepath.Join(dir, "other"), "A=other")
	vars := filepath.Join(dir, "vars")
	if err := os.Mkdir(vars, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(vars, "A"), "dir")

	both := []string{"RUNSECRETS_FILE=" + file, "RUNSECRETS_DIR=" + vars}
	tests := map[string]struct {
		env, args []string
		want      string
	}{
		"both variables, dir wins":  {both, nil, "dir"},
		"file then dir":             {nil, []string{"-f", file, "-d", vars}, "dir"},
		"dir then file":             {nil, []string{"-d", vars, "-f", file}, "file"},
		"options replace variables": {both, []string{"-f", other}, "other"},
		"without -- before command": {both[:1], nil, "file"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, stderr, code := runsecrets(t, tt.env, append(tt.args, "printenv", "A")...)
			if out != tt.want+"\n" || stderr != "" || code != 0 {
				t.Errorf("got %q, stderr %q, code %d; want %q", out, stderr, code, tt.want)
			}
		})
	}
}

func TestEmptySourceWarnsAndRuns(t *testing.T) {
	dir := t.TempDir()
	empty := write(t, filepath.Join(dir, ".empty"), "# nothing\n")
	for _, args := range [][]string{{"-f", empty}, {"-d", dir}} {
		out, stderr, code := runsecrets(t, nil, append(args, "echo", "started")...)
		if out != "started\n" || !strings.Contains(stderr, "warning: no variables in "+args[1]) || code != 0 {
			t.Errorf("%v: got %q, stderr %q, code %d", args, out, stderr, code)
		}
	}
}

func TestVersionAndHelp(t *testing.T) {
	if out, _, code := runsecrets(t, nil, "--version"); out != "runsecrets dev\n" || code != 0 {
		t.Errorf("version: got %q, code %d", out, code)
	}
	if out, _, code := runsecrets(t, nil, "--help"); !strings.Contains(out, "Usage:") || code != 0 {
		t.Errorf("help: got %q, code %d", out, code)
	}
}
