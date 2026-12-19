package appearance

import (
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"pkg.deepin.io/gir/gio-2.0"
	"pkg.deepin.io/lib/dbus1"
)

type fakeWMSetter struct {
	calls []string
	err   error
}

func (f *fakeWMSetter) ChangeCurrentWorkspaceBackground(flags dbus.Flags, uri string) error {
	f.calls = append(f.calls, uri)
	return f.err
}

type fakeImageBlurrer struct {
	calls []string
	err   error
}

func (f *fakeImageBlurrer) Get(flags dbus.Flags, source string) (string, error) {
	f.calls = append(f.calls, source)
	return "", f.err
}

type fakeURIStore struct {
	values   map[string][]string
	setCalls int
	setFail  bool
}

func (f *fakeURIStore) GetStrv(key string) []string {
	return f.values[key]
}

func (f *fakeURIStore) SetStrv(key string, value []string) bool {
	f.setCalls++
	if f.setFail {
		return false
	}
	if f.values == nil {
		f.values = make(map[string][]string)
	}
	f.values[key] = append([]string(nil), value...)
	return true
}

func TestUpdateBackgroundURI(t *testing.T) {
	tests := []struct {
		name         string
		values       map[string][]string
		setFail      bool
		uri          string
		want         []string
		wantErr      bool
		wantSetCalls int
	}{
		{
			name: "replaces index 0 and preserves other workspaces",
			values: map[string][]string{
				gsKeyBackgroundURIs: {
					"file:///old0.png",
					"file:///old1.png",
					"file:///old2.png",
				},
			},
			uri: "file:///new0.png",
			want: []string{
				"file:///new0.png",
				"file:///old1.png",
				"file:///old2.png",
			},
			wantSetCalls: 1,
		},
		{
			name: "creates the array when background-uris is empty",
			values: map[string][]string{
				gsKeyBackgroundURIs: nil,
			},
			uri:          "file:///new0.png",
			want:         []string{"file:///new0.png"},
			wantSetCalls: 1,
		},
		{
			name: "replaces the only entry",
			values: map[string][]string{
				gsKeyBackgroundURIs: {"file:///old0.png"},
			},
			uri:          "file:///new0.png",
			want:         []string{"file:///new0.png"},
			wantSetCalls: 1,
		},
		{
			name: "keeps the array unchanged when the URI is the same",
			values: map[string][]string{
				gsKeyBackgroundURIs: {"file:///same.png", "file:///old1.png"},
			},
			uri:          "file:///same.png",
			want:         []string{"file:///same.png", "file:///old1.png"},
			wantSetCalls: 1,
		},
		{
			name: "returns an error when SetStrv fails",
			values: map[string][]string{
				gsKeyBackgroundURIs: {"file:///old0.png"},
			},
			setFail:      true,
			uri:          "file:///new0.png",
			want:         []string{"file:///old0.png"},
			wantErr:      true,
			wantSetCalls: 1,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &fakeURIStore{
				values:  test.values,
				setFail: test.setFail,
			}

			err := updateBackgroundURI(store, test.uri)
			if test.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if !strings.Contains(err.Error(), gsKeyBackgroundURIs) {
					t.Fatalf("error %q does not mention %q", err, gsKeyBackgroundURIs)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if store.setCalls != test.wantSetCalls {
				t.Fatalf("SetStrv calls = %d, want %d", store.setCalls, test.wantSetCalls)
			}
			if got := store.values[gsKeyBackgroundURIs]; !reflect.DeepEqual(got, test.want) {
				t.Fatalf("background-uris = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestUpdateBackgroundURIDoesNotMutateSource(t *testing.T) {
	oldURIs := []string{"file:///old0.png", "file:///old1.png"}
	store := &fakeURIStore{
		values: map[string][]string{
			gsKeyBackgroundURIs: oldURIs,
		},
	}

	if err := updateBackgroundURI(store, "file:///new0.png"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"file:///old0.png", "file:///old1.png"}
	if !reflect.DeepEqual(oldURIs, want) {
		t.Fatalf("source slice was mutated: %#v, want %#v", oldURIs, want)
	}
}

func TestApplyBackground(t *testing.T) {
	const (
		file = "/tmp/wallpaper.png"
		uri  = "file:///tmp/wallpaper.png"
	)
	unknownMethodErr := dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownMethod"}

	t.Run("uses wm and leaves background-uris untouched when wm succeeds", func(t *testing.T) {
		wm := &fakeWMSetter{}
		blur := &fakeImageBlurrer{}
		fallbackCalls := 0

		err := applyBackground(wm, blur, file, uri, func(string) error {
			fallbackCalls++
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(wm.calls, []string{uri}) {
			t.Fatalf("wm calls = %#v, want %#v", wm.calls, []string{uri})
		}
		if fallbackCalls != 0 {
			t.Fatalf("fallback calls = %d, want 0", fallbackCalls)
		}
		if !reflect.DeepEqual(blur.calls, []string{file}) {
			t.Fatalf("imageBlur calls = %#v, want %#v", blur.calls, []string{file})
		}
	})

	t.Run("falls back to background-uris when wm returns UnknownMethod", func(t *testing.T) {
		wm := &fakeWMSetter{err: unknownMethodErr}
		blur := &fakeImageBlurrer{}
		var fallbackURIs []string

		err := applyBackground(wm, blur, file, uri, func(gotURI string) error {
			fallbackURIs = append(fallbackURIs, gotURI)
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(wm.calls, []string{uri}) {
			t.Fatalf("wm calls = %#v, want %#v", wm.calls, []string{uri})
		}
		if !reflect.DeepEqual(fallbackURIs, []string{uri}) {
			t.Fatalf("fallback calls = %#v, want %#v", fallbackURIs, []string{uri})
		}
		if !reflect.DeepEqual(blur.calls, []string{file}) {
			t.Fatalf("imageBlur calls = %#v, want %#v", blur.calls, []string{file})
		}
	})

	t.Run("returns an error when both wm and fallback fail", func(t *testing.T) {
		wm := &fakeWMSetter{err: unknownMethodErr}
		blur := &fakeImageBlurrer{}
		fallbackCalls := 0

		err := applyBackground(wm, blur, file, uri, func(string) error {
			fallbackCalls++
			return errors.New("gsettings unavailable")
		})
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
		if !strings.Contains(err.Error(), unknownMethodErr.Name) {
			t.Fatalf("error %q does not contain wm error %q", err, unknownMethodErr.Name)
		}
		if !strings.Contains(err.Error(), "gsettings unavailable") {
			t.Fatalf("error %q does not contain fallback error", err)
		}
		if fallbackCalls != 1 {
			t.Fatalf("fallback calls = %d, want 1", fallbackCalls)
		}
		if len(blur.calls) != 0 {
			t.Fatalf("imageBlur calls = %#v, want none", blur.calls)
		}
	})

	t.Run("ignores imageBlur errors after fallback succeeds", func(t *testing.T) {
		wm := &fakeWMSetter{err: unknownMethodErr}
		blur := &fakeImageBlurrer{err: errors.New("blur failed")}

		err := applyBackground(wm, blur, file, uri, func(string) error {
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(blur.calls) != 1 {
			t.Fatalf("imageBlur calls = %d, want 1", len(blur.calls))
		}
	})
}

func TestSetCurrentBackgroundURIWithNilSetting(t *testing.T) {
	m := &Manager{}
	if err := m.setCurrentBackgroundURI("file:///tmp/wallpaper.png"); err == nil {
		t.Fatal("expected an error for nil setting, got nil")
	}
}

// TestSetCurrentBackgroundURIWithMemoryGSettings runs against the real
// gio.Settings API inside a child test process that uses the memory GSettings
// backend, so it never touches the user's dconf database.
func TestSetCurrentBackgroundURIWithMemoryGSettings(t *testing.T) {
	if os.Getenv("GSETTINGS_BACKEND") != "memory" {
		cmd := exec.Command(os.Args[0],
			"-test.run=^TestSetCurrentBackgroundURIWithMemoryGSettings$")
		cmd.Env = append(os.Environ(), "GSETTINGS_BACKEND=memory")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("memory backend subprocess test failed: %v\n%s", err, out)
		}
		return
	}

	gs := gio.NewSettings(appearanceSchema)
	defer gs.Unref()
	m := &Manager{setting: gs}

	initial := []string{
		"file:///tmp/old0.png",
		"file:///tmp/old1.png",
		"file:///tmp/old2.png",
	}
	if !gs.SetStrv(gsKeyBackgroundURIs, initial) {
		t.Fatal("failed to set initial background-uris")
	}

	if err := m.setCurrentBackgroundURI("file:///tmp/new0.png"); err != nil {
		t.Fatalf("setCurrentBackgroundURI failed: %v", err)
	}
	want := []string{
		"file:///tmp/new0.png",
		"file:///tmp/old1.png",
		"file:///tmp/old2.png",
	}
	if got := gs.GetStrv(gsKeyBackgroundURIs); !reflect.DeepEqual(got, want) {
		t.Fatalf("background-uris = %#v, want %#v", got, want)
	}

	if !gs.SetStrv(gsKeyBackgroundURIs, []string{}) {
		t.Fatal("failed to clear background-uris")
	}
	if err := m.setCurrentBackgroundURI("file:///tmp/only.png"); err != nil {
		t.Fatalf("setCurrentBackgroundURI on empty list failed: %v", err)
	}
	want = []string{"file:///tmp/only.png"}
	if got := gs.GetStrv(gsKeyBackgroundURIs); !reflect.DeepEqual(got, want) {
		t.Fatalf("background-uris = %#v, want %#v", got, want)
	}
}
