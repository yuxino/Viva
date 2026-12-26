package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/yuxino/Viva/next/internal/library"
)

// Pause the worker, not the UI. No protected directories or native dialogs.
func TestQuitDuringInitialRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newSession(t.TempDir(), "zh-Hans")
		root := t.TempDir()
		if err := os.MkdirAll(a.home, 0700); err != nil {
			t.Fatal(err)
		}
		saved := filepath.Join(a.home, "session.json")
		const previous = `{"Root":"previous","Tabs":["draft.md"]}`
		if err := os.WriteFile(saved, []byte(previous), 0600); err != nil {
			t.Fatal(err)
		}
		ready, resume := make(chan struct{}), make(chan struct{})
		a.openRootWith(root, a.home, prefs{}, "", func(root, home string) (*library.Library, error) {
			close(ready)
			<-resume
			return library.Open(root, home)
		})
		<-ready
		if !a.unsafe() || !a.busy {
			t.Error("another open or import could start during loading")
		}
		if !a.mayQuit() || !a.mayQuit() {
			t.Errorf("initial read vetoed quit: %q", a.notice.Peek())
		}
		close(resume)
		synctest.Wait()
		if a.lib != nil || a.root != "" || a.stopWatch != nil {
			if a.stopWatch != nil {
				a.stopWatch()
			}
			if a.lib != nil {
				a.lib.Close()
			}
			t.Error("late read attached a workspace after quit")
		}
		requireBytes(t, saved, previous)
	})
}

func TestQuitStillProtectsWork(t *testing.T) {
	for _, scenario := range []string{"old workspace", "imported profile", "import", "draft", "saving", "write"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := newSession(t.TempDir(), "en")
				if scenario == "old workspace" {
					a, _ = editorFixture(t, "old file")
				}
				home := a.home
				if scenario == "imported profile" {
					home = filepath.Join(a.base, "import-fake")
				}
				resume := make(chan struct{})
				a.openRootWith(t.TempDir(), home, prefs{}, "", func(string, string) (*library.Library, error) {
					<-resume
					return nil, os.ErrNotExist
				})
				synctest.Wait()
				switch scenario {
				case "import":
					a.importing = true
				case "draft", "saving":
					a.showDocument(library.Document{Path: "draft.md"}, 0)
					if scenario == "draft" {
						a.current().st.Insert("unsaved")
					} else {
						a.current().saving = true
					}
				case "write":
					// A failed read must not leave a subsequent write cancellable.
					close(resume)
					synctest.Wait()
					if a.busy || a.cancelInitialRead != nil {
						t.Fatal("read state survived failed open")
					}
					a.busy = true
				}
				if !a.busy || a.mayQuit() {
					t.Error("quit bypassed outstanding work")
				}
				if scenario != "write" {
					close(resume)
					synctest.Wait()
				}
			})
		})
	}
}
