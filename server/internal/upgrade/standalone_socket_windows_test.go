//go:build windows

package upgrade

import (
	"archive/zip"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWindowsStandaloneLiveUpdaterSocket(t *testing.T) {
	for _, step := range []string{"activate", "rollback", "empty-snapshot"} {
		t.Run(step, func(t *testing.T) {
			root, err := os.MkdirTemp("", "uvp-")
			require.NoError(t, err)
			defer os.RemoveAll(root)
			write := func(name, data string) {
				path := filepath.Join(root, name)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
				require.NoError(t, os.WriteFile(path, []byte(data), 0600))
			}
			read := func(name string) string {
				data, err := os.ReadFile(filepath.Join(root, name))
				require.NoError(t, err)
				return string(data)
			}
			write("run/updater.pid", "1")
			sock := filepath.Join(root, "run", "updater.sock")
			listener, err := net.Listen("unix", sock)
			require.NoError(t, err)
			defer listener.Close()
			write("bin/"+serverBinaryFile, "old")
			write("version.json", `{"version":"1.2.2"}`)
			write("resource/public/index.html", "old")
			write("resource/public/uploads/user.png", "user")
			a := WindowsStandaloneAdapter{Layout: RegisteredLayout{Root: root, State: filepath.Join(root, "updater-state")}}
			r := TaskRecord{TaskID: strings.Repeat("a", 32), Phase: PhaseBackingUp, StagingPath: filepath.Join(t.TempDir(), "upgrade.zip")}
			switch step {
			case "activate":
				f, err := os.Create(r.StagingPath)
				require.NoError(t, err)
				z := zip.NewWriter(f)
				for _, name := range []string{"bin/" + serverBinaryFile, "resource/public/index.html", "version.json"} {
					w, err := z.Create("uvp/" + name)
					require.NoError(t, err)
					_, err = w.Write([]byte("new"))
					require.NoError(t, err)
				}
				require.NoError(t, z.Close())
				require.NoError(t, f.Close())
				require.NoError(t, a.Activate(t.Context(), r))
				require.Equal(t, "new", read("resource/public/index.html"))
			case "rollback":
				require.NoError(t, a.Backup(t.Context(), r))
				write("bin/"+serverBinaryFile, "new")
				write("resource/public/index.html", "new")
				require.NoError(t, a.restoreProgramSnapshot(r))
				require.Equal(t, "old", read("bin/"+serverBinaryFile))
				require.Equal(t, "old", read("resource/public/index.html"))
			case "empty-snapshot":
				backup, err := a.backupRoot(r)
				require.NoError(t, err)
				require.NoError(t, os.MkdirAll(filepath.Join(backup, "program"), 0700))
				require.Error(t, a.restoreProgramSnapshot(r))
				require.Equal(t, "old", read("bin/"+serverBinaryFile))
			}
			require.Equal(t, "user", read("resource/public/uploads/user.png"))
			require.FileExists(t, sock)
		})
	}
}
