package main

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestLauncherLeasesBootstrapAndCachedExecutable(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "cache")
	launcher, err := os.ReadFile(filepath.Join(repositoryRoot(t), "hk"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cmd/hk", "devtool", "bin"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, contents := range map[string]string{
		"hk": string(launcher), "go.mod": "module fixture\ngo 1.0\n", "go.sum": "",
		"bin/go": `#!/bin/sh
if [ "$1" = env ]; then echo go1.0; exit; fi
while [ "$1" != -o ]; do shift; done
echo building
read -r release
cp "$FIXTURE_BINARY" "$2"
`,
		"worker": "#!/bin/sh\necho running\nread -r release\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HK_STATE_DIR", state)
	t.Setenv("HK_CACHE_DIR", filepath.Join(state, "bin"))
	t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FIXTURE_BINARY", filepath.Join(dir, "worker"))
	checkLease := func(path string, held bool) {
		t.Helper()
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if held && !errors.Is(err, syscall.EWOULDBLOCK) || !held && err != nil {
			t.Fatalf("lease on %s (want held=%v): %v", path, held, err)
		}
	}
	for attempt := range 3 {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(dir, "hk"))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(out)
		if attempt < 2 {
			if !lines.Scan() || lines.Text() != "building" {
				t.Fatal("bootstrap never started")
			}
			checkLease(state, true)
			if attempt == 0 {
				if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
					t.Fatal(err)
				}
				if err := cmd.Wait(); err == nil {
					t.Fatal("interrupted bootstrap succeeded")
				}
				continue
			}
			if _, err := in.Write([]byte("go\n")); err != nil {
				t.Fatal(err)
			}
		}
		if !lines.Scan() || lines.Text() != "running" {
			t.Fatal("cached executable never started")
		}
		files, err := filepath.Glob(filepath.Join(state, "bin", "hk-*"))
		if err != nil || len(files) != 1 {
			t.Fatalf("cached binary: %v, %v", files, err)
		}
		checkLease(state, false)
		checkLease(files[0], true)
		if _, err := in.Write([]byte("exit\n")); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		checkLease(files[0], false)
	}
}
