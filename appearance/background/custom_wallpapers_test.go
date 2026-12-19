package background

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"pkg.deepin.io/gir/gio-2.0"
	"pkg.deepin.io/lib/log"
	dutils "pkg.deepin.io/lib/utils"
)

const customWallpaperTestChildEnv = "DDE_BACKGROUND_RETENTION_TEST_CHILD"

func TestMain(m *testing.M) {
	if logger == nil {
		// 零值 Logger 的 level 为 LevelDisable，避免新测试输出日志，也避免
		// 依赖 syslog/D-Bus。既有 goconvey 用例不受影响。
		SetLogger(&log.Logger{})
	}
	os.Exit(m.Run())
}

func writeTestWallpaperFile(t *testing.T, dir, name, content string, modTime time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := ioutil.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
	return path
}

func writeTestSeries(t *testing.T, dir string, base time.Time, names ...string) map[string]string {
	t.Helper()
	paths := make(map[string]string, len(names))
	for i, name := range names {
		paths[name] = writeTestWallpaperFile(t, dir, name, name,
			base.Add(time.Duration(i)*time.Minute))
	}
	return paths
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("expected %s to exist: %v", path, err)
	}
}

func assertNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("expected %s not to exist, got err=%v", path, err)
	}
}

func countManagedRegularFiles(t *testing.T, dir string) int {
	t.Helper()
	fileInfos, err := ioutil.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	count := 0
	for _, info := range fileInfos {
		if info.Mode().IsRegular() && isManagedWallpaperFile(info.Name()) {
			count++
		}
	}
	return count
}

func overrideTestEnv(base []string, overrides map[string]string) []string {
	env := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		key := entry
		if idx := strings.IndexByte(entry, '='); idx >= 0 {
			key = entry[:idx]
		}
		if _, ok := overrides[key]; ok {
			continue
		}
		env = append(env, entry)
	}
	for key, value := range overrides {
		env = append(env, key+"="+value)
	}
	return env
}

func TestCustomWallpaperManagedExtensions(t *testing.T) {
	managed := []string{
		"a.jpg", "a.JPG", "a.jpeg", "a.png", "a.bmp", "a.tif", "a.tiff", "a.gif",
		"a.mp4", "a.MKV", "a.webm", "a.avi", "a.mov", "a.m4v", "a.mpg",
		"a.mpeg", "a.wmv", "a.flv", "a.ts", "a.3gp", "a.ogv",
	}
	for _, name := range managed {
		if !isManagedWallpaperFile(name) {
			t.Errorf("expected %q to be managed", name)
		}
	}

	unmanaged := []string{
		"a.txt", "README", "a.jpg.bak", "a.webp", "a.svg", "a.png~", "a", ".hidden",
	}
	for _, name := range unmanaged {
		if isManagedWallpaperFile(name) {
			t.Errorf("expected %q not to be managed", name)
		}
	}
}

func TestCustomWallpaperSizeThreshold(t *testing.T) {
	limit := int64(customWallpaperCopyThreshold)
	if limit != 100*1024*1024 {
		t.Fatalf("customWallpaperCopyThreshold = %d, want %d", limit, 100*1024*1024)
	}
	tests := []struct {
		size int64
		want bool
	}{
		{0, true},
		{limit - 1, true},
		{limit, false},
		{limit + 1, false},
		{limit * 2, false},
	}
	for _, test := range tests {
		if got := shouldCopyToCustomWallpapers(test.size); got != test.want {
			t.Errorf("shouldCopyToCustomWallpapers(%d) = %v, want %v",
				test.size, got, test.want)
		}
	}
}

func TestCustomWallpaperLocalPath(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"/tmp/a.png", "/tmp/a.png"},
		{" /tmp/a.png\n", "/tmp/a.png"},
		{"file:///tmp/a.png", "/tmp/a.png"},
		{"file:///tmp/a%20b.png", "/tmp/a b.png"},
		{"https://example.com/a.png", ""},
		{"smb://server/share/a.png", ""},
		{"relative/a.png", ""},
		{"", ""},
	}
	for _, test := range tests {
		if got := localWallpaperPath(test.in); got != test.want {
			t.Errorf("localWallpaperPath(%q) = %q, want %q", test.in, got, test.want)
		}
	}
}

func TestCustomWallpaperReadDynamicWallpaper(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dynamicWallpaper")

	if err := ioutil.WriteFile(path, []byte("  /tmp/video.mp4 \n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := readDynamicWallpaperPath(path); got != "/tmp/video.mp4" {
		t.Fatalf("readDynamicWallpaperPath = %q, want %q", got, "/tmp/video.mp4")
	}

	if err := ioutil.WriteFile(path, []byte(" \n\t"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := readDynamicWallpaperPath(path); got != "" {
		t.Fatalf("readDynamicWallpaperPath(blank) = %q, want empty", got)
	}

	if got := readDynamicWallpaperPath(filepath.Join(dir, "missing")); got != "" {
		t.Fatalf("readDynamicWallpaperPath(missing) = %q, want empty", got)
	}
}

func TestCustomWallpaperReadCategoryPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "categories.json")
	content := `{
		"version": 1,
		"categories": [
			{"name": "A", "paths": [" /tmp/a.png ", "/tmp/b.mp4", "relative.png", 42]},
			{"name": "B", "paths": ["/tmp/a.png", "/tmp/c.gif"]},
			{"name": "C"},
			{"name": "D", "paths": "/not-an-array"},
			"not-an-object"
		]
	}`
	if err := ioutil.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	want := []string{"/tmp/a.png", "/tmp/b.mp4", "/tmp/c.gif"}
	if got := readCategoryWallpaperPaths(path); !reflect.DeepEqual(got, want) {
		t.Fatalf("readCategoryWallpaperPaths = %#v, want %#v", got, want)
	}

	invalidContents := []string{
		"garbage",
		`{"categories": 1}`,
		`[]`,
	}
	for _, invalid := range invalidContents {
		if err := ioutil.WriteFile(path, []byte(invalid), 0644); err != nil {
			t.Fatal(err)
		}
		if got := readCategoryWallpaperPaths(path); len(got) != 0 {
			t.Fatalf("readCategoryWallpaperPaths(%s) = %#v, want empty", invalid, got)
		}
	}

	if got := readCategoryWallpaperPaths(filepath.Join(dir, "missing")); len(got) != 0 {
		t.Fatalf("readCategoryWallpaperPaths(missing) = %#v, want empty", got)
	}
}

func TestCustomWallpaperShrinkCache(t *testing.T) {
	t.Run("limit 10 and mtime LRU", func(t *testing.T) {
		dir := t.TempDir()
		base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		names := []string{
			"img00.png", "img01.png", "img02.png", "img03.png",
			"img04.png", "img05.png", "img06.png", "img07.png",
			"vid00.mp4", "vid01.mp4", "vid02.mp4", "vid03.mp4",
		}
		paths := writeTestSeries(t, dir, base, names...)

		notes := writeTestWallpaperFile(t, dir, "notes.txt", "keep", base.Add(-time.Hour))
		folder := filepath.Join(dir, "folder.png")
		if err := os.Mkdir(folder, 0755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link.png")
		if err := os.Symlink(paths["img07.png"], link); err != nil {
			t.Fatal(err)
		}

		var deleted []string
		shrinkCustomWallpapersCache(dir, nil, 10, os.Remove, func(file string) {
			deleted = append(deleted, file)
		})

		wantDeleted := []string{paths["img00.png"], paths["img01.png"]}
		if !reflect.DeepEqual(deleted, wantDeleted) {
			t.Fatalf("deleted = %#v, want %#v", deleted, wantDeleted)
		}
		for _, name := range names {
			if name == "img00.png" || name == "img01.png" {
				assertNotExist(t, paths[name])
			} else {
				assertExists(t, paths[name])
			}
		}
		assertExists(t, notes)
		assertExists(t, folder)
		assertExists(t, link)
		if got := countManagedRegularFiles(t, dir); got != 10 {
			t.Fatalf("managed file count = %d, want 10", got)
		}
	})

	t.Run("pinned files are retained", func(t *testing.T) {
		dir := t.TempDir()
		base := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
		names := make([]string, 0, 12)
		for i := 0; i < 12; i++ {
			names = append(names, fmt.Sprintf("img%02d.png", i))
		}
		paths := writeTestSeries(t, dir, base, names...)

		pinned := []string{
			"  " + paths["img00.png"] + "\n",
			dutils.EncodeURI(paths["img01.png"], dutils.SCHEME_FILE),
			paths["img02.png"],
			"img03.png", // relative path must not pin img03.png
			"https://example.com/system.png",
			filepath.Join(dir, "missing.png"),
		}
		var deleted []string
		shrinkCustomWallpapersCache(dir, pinned, 10, os.Remove, func(file string) {
			deleted = append(deleted, file)
		})

		wantDeleted := []string{paths["img03.png"], paths["img04.png"]}
		if !reflect.DeepEqual(deleted, wantDeleted) {
			t.Fatalf("deleted = %#v, want %#v", deleted, wantDeleted)
		}
		if got := countManagedRegularFiles(t, dir); got != 10 {
			t.Fatalf("managed file count = %d, want 10", got)
		}
	})

	t.Run("pinned count equal to limit evicts all unpinned", func(t *testing.T) {
		dir := t.TempDir()
		base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
		names := make([]string, 0, 12)
		for i := 0; i < 12; i++ {
			names = append(names, fmt.Sprintf("img%02d.png", i))
		}
		paths := writeTestSeries(t, dir, base, names...)

		pinned := make([]string, 0, 10)
		for _, name := range names[:10] {
			pinned = append(pinned, paths[name])
		}
		var deleted []string
		shrinkCustomWallpapersCache(dir, pinned, 10, os.Remove, func(file string) {
			deleted = append(deleted, file)
		})

		wantDeleted := []string{paths["img10.png"], paths["img11.png"]}
		if !reflect.DeepEqual(deleted, wantDeleted) {
			t.Fatalf("deleted = %#v, want %#v", deleted, wantDeleted)
		}
		if got := countManagedRegularFiles(t, dir); got != 10 {
			t.Fatalf("managed file count = %d, want 10", got)
		}
	})

	t.Run("pinned count above limit evicts all unpinned", func(t *testing.T) {
		dir := t.TempDir()
		base := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
		names := make([]string, 0, 12)
		for i := 0; i < 12; i++ {
			names = append(names, fmt.Sprintf("img%02d.png", i))
		}
		paths := writeTestSeries(t, dir, base, names...)

		pinned := make([]string, 0, 11)
		for _, name := range names[:11] {
			pinned = append(pinned, paths[name])
		}
		var deleted []string
		shrinkCustomWallpapersCache(dir, pinned, 10, os.Remove, func(file string) {
			deleted = append(deleted, file)
		})

		wantDeleted := []string{paths["img11.png"]}
		if !reflect.DeepEqual(deleted, wantDeleted) {
			t.Fatalf("deleted = %#v, want %#v", deleted, wantDeleted)
		}
		if got := countManagedRegularFiles(t, dir); got != 11 {
			t.Fatalf("managed file count = %d, want 11", got)
		}
	})

	t.Run("within limit deletes nothing", func(t *testing.T) {
		dir := t.TempDir()
		base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
		names := make([]string, 0, 10)
		for i := 0; i < 10; i++ {
			names = append(names, fmt.Sprintf("img%02d.png", i))
		}
		writeTestSeries(t, dir, base, names...)

		var deleted []string
		shrinkCustomWallpapersCache(dir, nil, 10, os.Remove, func(file string) {
			deleted = append(deleted, file)
		})
		if len(deleted) != 0 {
			t.Fatalf("deleted = %#v, want none", deleted)
		}
		if got := countManagedRegularFiles(t, dir); got != 10 {
			t.Fatalf("managed file count = %d, want 10", got)
		}
	})

	t.Run("deletion failure is logged and does not stop cleanup", func(t *testing.T) {
		dir := t.TempDir()
		base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
		names := make([]string, 0, 12)
		for i := 0; i < 12; i++ {
			names = append(names, fmt.Sprintf("img%02d.png", i))
		}
		paths := writeTestSeries(t, dir, base, names...)

		failingPath := paths["img00.png"]
		removeFn := func(file string) error {
			if file == failingPath {
				return errors.New("simulated remove failure")
			}
			return os.Remove(file)
		}
		var deleted []string
		shrinkCustomWallpapersCache(dir, nil, 10, removeFn, func(file string) {
			deleted = append(deleted, file)
		})

		wantDeleted := []string{paths["img01.png"]}
		if !reflect.DeepEqual(deleted, wantDeleted) {
			t.Fatalf("deleted = %#v, want %#v", deleted, wantDeleted)
		}
		assertExists(t, failingPath)
		assertNotExist(t, paths["img01.png"])
	})
}

func TestCustomWallpaperReuseUpdatesMtime(t *testing.T) {
	dir := t.TempDir()
	reuseTime := time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)
	base := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

	reused := writeTestWallpaperFile(t, dir, "reuse.png", "reuse", reuseTime)
	names := make([]string, 0, 11)
	for i := 0; i < 11; i++ {
		names = append(names, fmt.Sprintf("old%02d.png", i))
	}
	paths := writeTestSeries(t, dir, base, names...)

	updateModTime(reused)
	info, err := os.Stat(reused)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().After(base.Add(10 * time.Minute)) {
		t.Fatalf("mtime was not refreshed: %v", info.ModTime())
	}

	var deleted []string
	shrinkCustomWallpapersCache(dir, nil, 10, os.Remove, func(file string) {
		deleted = append(deleted, file)
	})
	wantDeleted := []string{paths["old00.png"], paths["old01.png"]}
	if !reflect.DeepEqual(deleted, wantDeleted) {
		t.Fatalf("deleted = %#v, want %#v", deleted, wantDeleted)
	}
	assertExists(t, reused)
}

// TestCustomWallpaperPrepareRetention runs prepare/shrinkCache end to end in a
// child process with a temporary HOME and the memory GSettings backend, so the
// user's real wallpapers, GXDE configs and dconf are never touched.
func TestCustomWallpaperPrepareRetention(t *testing.T) {
	if os.Getenv(customWallpaperTestChildEnv) != "retention" {
		tmpHome := t.TempDir()
		cmd := exec.Command(os.Args[0],
			"-test.run=^TestCustomWallpaperPrepareRetention$", "-test.v")
		cmd.Env = overrideTestEnv(os.Environ(), map[string]string{
			"HOME":                      tmpHome,
			"XDG_CONFIG_HOME":           filepath.Join(tmpHome, ".config"),
			"GSETTINGS_BACKEND":         "memory",
			customWallpaperTestChildEnv: "retention",
		})
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("memory backend subprocess test failed: %v\n%s", err, out)
		}
		return
	}

	cacheDir := customWallpapersCacheDir
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("mkdir cache dir: %v", err)
	}

	base := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	names := []string{
		"img00.png", "img01.png", "img02.png", "img03.png", "img04.png",
		"img05.png", "img06.png", "img07.png", "img08.png", "img09.png",
		"img10.png", "vid00.mp4",
	}
	paths := writeTestSeries(t, cacheDir, base, names...)

	homeConfig := filepath.Join(os.Getenv("HOME"), ".config", "GXDE")
	dynDir := filepath.Join(homeConfig, "dde-file-manager")
	if err := os.MkdirAll(dynDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := ioutil.WriteFile(filepath.Join(dynDir, "dynamicWallpaper"),
		[]byte("  "+paths["img00.png"]+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	catDir := filepath.Join(homeConfig, "gxde-wallpaper-chooser")
	if err := os.MkdirAll(catDir, 0755); err != nil {
		t.Fatal(err)
	}
	categories, err := json.Marshal(map[string]interface{}{
		"version": 1,
		"categories": []map[string]interface{}{
			{
				"name":  "Pinned",
				"paths": []string{paths["img01.png"], paths["vid00.mp4"]},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ioutil.WriteFile(filepath.Join(catDir, "categories.json"), categories, 0644); err != nil {
		t.Fatal(err)
	}

	gs := gio.NewSettings("com.deepin.dde.appearance")
	if gs == nil {
		t.Fatal("failed to create appearance gsettings")
	}
	if !gs.SetStrv("background-uris", []string{
		dutils.EncodeURI(paths["img02.png"], dutils.SCHEME_FILE),
	}) {
		gs.Unref()
		t.Fatal("failed to set background-uris")
	}
	gs.Unref()

	notes := writeTestWallpaperFile(t, cacheDir, "notes.txt", "keep", base.Add(-time.Hour))
	folder := filepath.Join(cacheDir, "folder.png")
	if err := os.Mkdir(folder, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(cacheDir, "link.png")
	if err := os.Symlink(paths["img00.png"], link); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var deleted []string
	oldCallback := customWallpaperDeleteCallback
	customWallpaperDeleteCallback = func(file string) {
		mu.Lock()
		deleted = append(deleted, file)
		mu.Unlock()
	}
	defer func() {
		customWallpaperDeleteCallback = oldCallback
	}()

	srcDir := t.TempDir()
	srcPath := filepath.Join(srcDir, "new-source.jpg")
	if err := ioutil.WriteFile(srcPath, []byte("retention test source"), 0644); err != nil {
		t.Fatal(err)
	}
	sum, err := sumFileMd5(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	newPath, err := prepare(srcPath)
	if err != nil {
		t.Fatalf("prepare failed: %v", err)
	}
	wantNewPath := filepath.Join(cacheDir, sum+".jpg")
	if newPath != wantNewPath {
		t.Fatalf("prepare returned %q, want %q", newPath, wantNewPath)
	}
	assertExists(t, newPath)

	wantDeleted := []string{paths["img03.png"], paths["img04.png"], paths["img05.png"]}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(deleted)
		mu.Unlock()
		if n >= len(wantDeleted) {
			break
		}
		if time.Now().After(deadline) {
			mu.Lock()
			got := append([]string(nil), deleted...)
			mu.Unlock()
			t.Fatalf("timed out waiting for shrinkCache, deleted=%#v", got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	gotDeleted := append([]string(nil), deleted...)
	mu.Unlock()
	if !reflect.DeepEqual(gotDeleted, wantDeleted) {
		t.Fatalf("deleted = %#v, want %#v", gotDeleted, wantDeleted)
	}
	for _, path := range wantDeleted {
		assertNotExist(t, path)
	}
	for _, name := range []string{
		"img00.png", "img01.png", "img02.png", "vid00.mp4",
		"img06.png", "img07.png", "img08.png", "img09.png", "img10.png",
	} {
		assertExists(t, paths[name])
	}
	assertExists(t, newPath)
	assertExists(t, notes)
	assertExists(t, folder)
	assertExists(t, link)
	if got := countManagedRegularFiles(t, cacheDir); got != 10 {
		t.Fatalf("managed file count = %d, want 10", got)
	}

	// 复用到已有缓存文件时应刷新 mtime，且不会再次触发清理。
	reusePath := paths["img06.png"]
	oldMtime := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(reusePath, oldMtime, oldMtime); err != nil {
		t.Fatal(err)
	}
	gotReuse, err := prepare(reusePath)
	if err != nil {
		t.Fatalf("prepare reuse failed: %v", err)
	}
	if gotReuse != reusePath {
		t.Fatalf("prepare reuse returned %q, want %q", gotReuse, reusePath)
	}
	info, err := os.Stat(reusePath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().After(oldMtime) {
		t.Fatalf("mtime was not refreshed on reuse: %v", info.ModTime())
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	finalDeleted := append([]string(nil), deleted...)
	mu.Unlock()
	if !reflect.DeepEqual(finalDeleted, wantDeleted) {
		t.Fatalf("reuse triggered extra deletions: %#v", finalDeleted)
	}
}

// TestCustomWallpaperPrepareSizeLimit 在临时 HOME 子进程中验证 100 MiB 阈值：
// >= 100 MiB 的稀疏图片不复制、不写库、不触发清理，直接返回原路径；
// 小文件仍正常复制并触发 retention 清理。
func TestCustomWallpaperPrepareSizeLimit(t *testing.T) {
	if os.Getenv(customWallpaperTestChildEnv) != "size" {
		tmpHome := t.TempDir()
		cmd := exec.Command(os.Args[0],
			"-test.run=^TestCustomWallpaperPrepareSizeLimit$", "-test.v")
		cmd.Env = overrideTestEnv(os.Environ(), map[string]string{
			"HOME":                      tmpHome,
			"XDG_CONFIG_HOME":           filepath.Join(tmpHome, ".config"),
			"GSETTINGS_BACKEND":         "memory",
			customWallpaperTestChildEnv: "size",
		})
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("memory backend subprocess test failed: %v\n%s", err, out)
		}
		return
	}

	cacheDir := customWallpapersCacheDir
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("mkdir cache dir: %v", err)
	}

	base := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	names := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		names = append(names, fmt.Sprintf("old%02d.png", i))
	}
	paths := writeTestSeries(t, cacheDir, base, names...)

	var mu sync.Mutex
	var deleted []string
	oldCallback := customWallpaperDeleteCallback
	customWallpaperDeleteCallback = func(file string) {
		mu.Lock()
		deleted = append(deleted, file)
		mu.Unlock()
	}
	defer func() {
		customWallpaperDeleteCallback = oldCallback
	}()

	srcDir := t.TempDir()
	largePath := filepath.Join(srcDir, "large.png")
	f, err := os.Create(largePath)
	if err != nil {
		t.Fatalf("create sparse file: %v", err)
	}
	defer os.Remove(largePath)
	if _, err := f.Write([]byte("\x89PNG\r\n\x1a\n")); err != nil {
		f.Close()
		t.Fatalf("write png header: %v", err)
	}
	if err := f.Truncate(int64(customWallpaperCopyThreshold)); err != nil {
		f.Close()
		t.Fatalf("truncate sparse file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close sparse file: %v", err)
	}

	info, err := os.Stat(largePath)
	if err != nil {
		t.Fatalf("stat sparse file: %v", err)
	}
	if info.Size() != int64(customWallpaperCopyThreshold) {
		t.Fatalf("sparse file size = %d, want %d", info.Size(), customWallpaperCopyThreshold)
	}
	if !IsBackgroundFile(largePath) {
		t.Fatal("sparse large png should pass IsBackgroundFile")
	}

	gotLarge, err := Prepare(largePath)
	if err != nil {
		t.Fatalf("Prepare(large) failed: %v", err)
	}
	if gotLarge != largePath {
		t.Fatalf("Prepare(large) = %q, want original path %q", gotLarge, largePath)
	}
	if got := countManagedRegularFiles(t, cacheDir); got != len(names) {
		t.Fatalf("large file was copied into library: managed count = %d, want %d", got, len(names))
	}

	// 大文件不应触发异步 shrinkCache。
	time.Sleep(1200 * time.Millisecond)
	mu.Lock()
	deletedAfterLarge := append([]string(nil), deleted...)
	mu.Unlock()
	if len(deletedAfterLarge) != 0 {
		t.Fatalf("Prepare(large) triggered shrinkCache: %#v", deletedAfterLarge)
	}
	if got := countManagedRegularFiles(t, cacheDir); got != len(names) {
		t.Fatalf("managed count after Prepare(large) = %d, want %d", got, len(names))
	}
	for _, name := range names {
		assertExists(t, paths[name])
	}

	smallPath := filepath.Join(srcDir, "small.png")
	smallData := append([]byte("\x89PNG\r\n\x1a\n"), []byte("small png")...)
	if err := ioutil.WriteFile(smallPath, smallData, 0644); err != nil {
		t.Fatal(err)
	}
	if !IsBackgroundFile(smallPath) {
		t.Fatal("small png should pass IsBackgroundFile")
	}
	sum, err := sumFileMd5(smallPath)
	if err != nil {
		t.Fatal(err)
	}
	gotSmall, err := Prepare(smallPath)
	if err != nil {
		t.Fatalf("Prepare(small) failed: %v", err)
	}
	wantSmall := filepath.Join(cacheDir, sum+".png")
	if gotSmall != wantSmall {
		t.Fatalf("Prepare(small) = %q, want copied path %q", gotSmall, wantSmall)
	}
	assertExists(t, wantSmall)

	wantDeleted := []string{paths["old00.png"], paths["old01.png"], paths["old02.png"]}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(deleted)
		mu.Unlock()
		if n >= len(wantDeleted) {
			break
		}
		if time.Now().After(deadline) {
			mu.Lock()
			got := append([]string(nil), deleted...)
			mu.Unlock()
			t.Fatalf("timed out waiting for shrinkCache, deleted=%#v", got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	gotDeleted := append([]string(nil), deleted...)
	mu.Unlock()
	if !reflect.DeepEqual(gotDeleted, wantDeleted) {
		t.Fatalf("deleted = %#v, want %#v", gotDeleted, wantDeleted)
	}
	for _, path := range wantDeleted {
		assertNotExist(t, path)
	}
	assertExists(t, wantSmall)
	if got := countManagedRegularFiles(t, cacheDir); got != 10 {
		t.Fatalf("managed file count = %d, want 10", got)
	}

	// 测试结束前显式清理大型稀疏源文件。
	if err := os.Remove(largePath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("cleanup sparse file: %v", err)
	}
	assertNotExist(t, largePath)
}
