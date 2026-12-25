package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pluginFixture(t *testing.T, change func(*tar.Header, []byte) []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	fixtureOK(fs.WalkDir(shippedPlugin, "plugins", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := shippedPlugin.ReadFile(path)
		if err != nil {
			return err
		}
		h := tar.Header{Name: strings.TrimPrefix(path, "plugins/"), Mode: 0600}
		if change != nil {
			data = change(&h, data)
		}
		h.Size = int64(len(data))
		if err := tw.WriteHeader(&h); err != nil {
			return err
		}
		_, err = tw.Write(data)
		return err
	}))
	fixtureOK(tw.Close())
	fixtureOK(gz.Close())
	return buf.Bytes()
}

// Build the actual command with only its HTTPS transport replaced. The
// installed package, checksums and native Codex discovery all use real paths.
func TestPluginInstallSmoke(t *testing.T) {
	if os.Getenv("WRANGLR_PLUGIN_SMOKE") != "1" {
		t.Skip("run by check-cli")
	}
	codex, err := exec.LookPath("codex")
	fixtureOK(err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	fixtureOK(err)
	for _, d := range []string{"codex", "project", "tmp"} {
		mkdir(t, filepath.Join(dir, d))
	}
	tag := "v" + pluginVersion
	name := "wranglr-plugin_" + tag + ".tar.gz"
	data := pluginFixture(t, nil)
	write(t, filepath.Join(dir, "SHA256SUMS"), fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name), 0600)
	path := filepath.Join(dir, "transport.go")
	write(t, path, fmt.Sprintf(`package main
 import "os"
 func fetchPluginAsset(tag,name string,limit int64)([]byte,error){
 if tag!=%q||(name!=%q&&name!="SHA256SUMS"){panic("wrong release request")}
 return os.ReadFile(%q+"/"+name)
 }`, tag, name, dir), 0600)
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{"plugin_fetch.go": path}})
	fixtureOK(err)
	overlayPath := filepath.Join(dir, "overlay.json")
	write(t, overlayPath, string(overlay), 0600)
	binary := filepath.Join(dir, "wranglr")
	build := exec.Command("go", "build", "-overlay", overlayPath, "-ldflags", "-X 'main.cliVersion=wranglr "+pluginVersion+"'", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	t.Setenv("TMPDIR", filepath.Join(dir, "tmp"))
	t.Setenv("PATH", filepath.Dir(codex)+":"+os.Getenv("PATH"))
	t.Chdir(filepath.Join(dir, "project"))
	for _, selection := range []string{"explicit", "default"} {
		t.Run(selection, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
			env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + os.Getenv("TMPDIR")}
			if selection == "default" {
				fixtureOK(os.Unsetenv("CODEX_HOME"))
				mkdir(t, filepath.Join(home, ".codex"))
			} else {
				env = append(env, "CODEX_HOME="+os.Getenv("CODEX_HOME"))
			}
			write(t, filepath.Join(dir, name), string(data), 0600)
			for i := range 2 {
				cmd := exec.Command(binary, "plugin", "install")
				cmd.Env = env
				if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), pluginID) {
					t.Fatalf("install %d: %v %s", i, err, out)
				}
				if i == 0 {
					fixtureOK(os.Remove(filepath.Join(dir, name)))
				}
			}
			cwd, err := os.Getwd()
			fixtureOK(err)
			if err := checkSkills(cwd, leadSkill); err != nil {
				t.Fatal(err)
			}
		})
	}
}
