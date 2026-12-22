// Command runsecrets loads secrets from mounted files into the environment and
// then replaces itself with the given command.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"runsecrets/internal/dotenv"
)

const (
	defaultFile = "/run/secrets/env"

	// Exit codes follow env(1) and docker run.
	exitFailure    = 125
	exitCannotExec = 126
	exitNotFound   = 127
)

const usage = `runsecrets loads secrets from files into the environment and runs a command.

Usage:
  runsecrets [options] [--] command [args...]
  runsecrets [options] --check

Options:
  -f, --file PATH   read a .env file (repeatable)
  -d, --dir PATH    read a directory: file name = variable, contents = value (repeatable)
      --check       print the variable names that would be set, never the values
      --version     print the version

Without -f and -d, runsecrets reads $RUNSECRETS_FILE and $RUNSECRETS_DIR if they are set,
otherwise ` + defaultFile + `. Later sources override earlier ones, and
all of them override variables that are already set.
`

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

type source struct {
	path string
	dir  bool
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run returns an exit code only if the command was not started.
func run(args []string, stdout, stderr io.Writer) int {
	var sources []source
	add := func(dir bool) func(string) error {
		return func(path string) error {
			if path == "" {
				return errors.New("empty path")
			}
			sources = append(sources, source{path, dir})
			return nil
		}
	}
	flags := flag.NewFlagSet("runsecrets", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Func("f", "", add(false))
	flags.Func("file", "", add(false))
	flags.Func("d", "", add(true))
	flags.Func("dir", "", add(true))
	check := flags.Bool("check", false, "")
	showVersion := flags.Bool("version", false, "")

	fail := func(code int, err error) int {
		fmt.Fprintln(stderr, "runsecrets:", err)
		return code
	}

	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, usage)
		return 0
	} else if err != nil {
		return fail(exitFailure, fmt.Errorf("%w (see runsecrets --help)", err))
	}
	if *showVersion {
		fmt.Fprintln(stdout, "runsecrets", version)
		return 0
	}
	command := flags.Args()
	if len(command) == 0 && !*check {
		return fail(exitFailure, errors.New("no command given (see runsecrets --help); overriding the entrypoint in Docker also drops the image's CMD, so repeat it"))
	}

	if len(sources) == 0 {
		sources = defaultSources()
	}
	var vars []dotenv.Var
	for _, s := range sources {
		loaded, err := s.load()
		if err != nil {
			return fail(exitFailure, err)
		}
		if len(loaded) == 0 {
			fmt.Fprintf(stderr, "runsecrets: warning: no variables in %s\n", s.path)
		}
		vars = append(vars, loaded...)
	}

	if *check {
		names := make([]string, len(vars))
		for i, v := range vars {
			names[i] = v.Name
		}
		slices.Sort(names)
		for _, name := range slices.Compact(names) {
			fmt.Fprintln(stdout, name)
		}
		return 0
	}

	for _, v := range vars {
		if err := os.Setenv(v.Name, v.Value); err != nil {
			return fail(exitFailure, fmt.Errorf("cannot set %s", v.Name))
		}
	}

	// The lookup runs after Setenv so that a PATH from a file is respected.
	path, err := exec.LookPath(command[0])
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return fail(exitNotFound, fmt.Errorf("command not found: %s", command[0]))
		}
		return fail(exitCannotExec, err)
	}
	// Replacing the process keeps the PID, so the command gets signals directly.
	err = syscall.Exec(path, command, os.Environ())
	if errors.Is(err, syscall.E2BIG) {
		err = fmt.Errorf("%w; the secrets or arguments exceed the kernel limit", err)
	}
	return fail(exitCannotExec, fmt.Errorf("cannot run %s: %w", path, err))
}

func defaultSources() []source {
	var sources []source
	if path := os.Getenv("RUNSECRETS_FILE"); path != "" {
		sources = append(sources, source{path: path})
	}
	if path := os.Getenv("RUNSECRETS_DIR"); path != "" {
		sources = append(sources, source{path: path, dir: true})
	}
	if len(sources) == 0 {
		sources = append(sources, source{path: defaultFile})
	}
	return sources
}

func (s source) load() ([]dotenv.Var, error) {
	if s.dir {
		return loadDir(s.path)
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, readError(err)
	}
	vars, err := dotenv.Parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	return vars, nil
}

func loadDir(dir string) ([]dotenv.Var, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, readError(err)
	}
	var vars []dotenv.Var
	for _, e := range entries {
		// Kubernetes keeps its bookkeeping in dot entries such as "..data".
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		info, err := os.Stat(path) // follows symlinks, unlike e.Info
		if err != nil {
			return nil, readError(err)
		}
		if info.IsDir() {
			continue
		}
		if !dotenv.ValidName(e.Name()) {
			return nil, fmt.Errorf("%s: file name is not a valid variable name", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, readError(err)
		}
		value := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
		if strings.IndexByte(value, 0) >= 0 {
			return nil, fmt.Errorf("%s: NUL byte in file", path)
		}
		vars = append(vars, dotenv.Var{Name: e.Name(), Value: value})
	}
	return vars, nil
}

func readError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%w; is the secret mounted?", err)
	case errors.Is(err, syscall.EISDIR):
		return fmt.Errorf("%w; Docker creates one when the host file does not exist", err)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("%w; the container user (uid %d) must be able to read it", err, os.Getuid())
	}
	return err
}
