package background

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"io/ioutil"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"pkg.deepin.io/gir/gio-2.0"
	dutils "pkg.deepin.io/lib/utils"
	"pkg.deepin.io/lib/xdg/basedir"
)

const (
	customWallpaperAppearanceSchema = "com.deepin.dde.appearance"
	customWallpaperBackgroundKey    = "background-uris"
	// customWallpaperCopyThreshold 是复制到壁纸库的大小上限（100 MiB）：
	// 大于等于该值的文件不复制，直接使用原文件路径。
	customWallpaperCopyThreshold = 100 * 1024 * 1024
)

// managedWallpaperExts 是 custom wallpapers retention v1 管理的顶层媒体文件
// 扩展名白名单（图片 + 视频，比较时不区分大小写）。
var managedWallpaperExts = map[string]struct{}{
	".jpg": {}, ".jpeg": {}, ".png": {}, ".bmp": {}, ".tiff": {}, ".tif": {}, ".gif": {},
	".mp4": {}, ".mkv": {}, ".webm": {}, ".avi": {}, ".mov": {}, ".m4v": {},
	".mpg": {}, ".mpeg": {}, ".wmv": {}, ".flv": {}, ".ts": {}, ".3gp": {}, ".ogv": {},
}

func sumFileMd5(filename string) (string, error) {
	f, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func updateModTime(file string) {
	now := time.Now()
	err := os.Chtimes(file, now, now)
	if err != nil {
		logger.Warning("failed to update cache file modify time:", err)
	}
}

func prepare(image string) (string, error) {
	// image is not uri
	logger.Debug("prepare", image)
	if strings.HasPrefix(image, customWallpapersCacheDir) {
		updateModTime(image)
		return image, nil
	}

	info, err := os.Stat(image)
	if err != nil {
		return "", err
	}
	if !shouldCopyToCustomWallpapers(info.Size()) {
		logger.Debugf("skip copying large wallpaper %q: size %d >= %d",
			image, info.Size(), customWallpaperCopyThreshold)
		return image, nil
	}

	md5sum, err := sumFileMd5(image)
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(image)
	cacheFileBaseName := md5sum + ext
	cacheFile := filepath.Join(customWallpapersCacheDir, cacheFileBaseName)
	_, err = os.Stat(cacheFile)
	if err != nil {
		// copy image to cacheFile
		os.MkdirAll(customWallpapersCacheDir, 0755)
		err = dutils.CopyFile(image, cacheFile)
		if err != nil {
			return "", err
		}

		time.AfterFunc(time.Second, func() {
			shrinkCache(cacheFileBaseName)
		})
	} else {
		updateModTime(cacheFile)
	}

	return cacheFile, nil
}

func isManagedWallpaperFile(name string) bool {
	_, ok := managedWallpaperExts[strings.ToLower(filepath.Ext(name))]
	return ok
}

func shouldCopyToCustomWallpapers(size int64) bool {
	return size < customWallpaperCopyThreshold
}

// localWallpaperPath 将 gsettings/config 中的本地路径或 file URI 转为干净的
// 绝对路径；相对路径与非 file 协议 URI 返回空字符串。
func localWallpaperPath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if dutils.IsURI(value) {
		if !strings.EqualFold(dutils.GetURIScheme(value), "file") {
			return ""
		}
		value = dutils.DecodeURI(value)
	}
	if value == "" || !filepath.IsAbs(value) {
		return ""
	}
	return filepath.Clean(value)
}

// gxdeConfigRoots 返回 GXDE 配置目录候选：动态壁纸配置使用 ~/.config，
// 部分工具使用 $XDG_CONFIG_HOME；两者不同时都检查，避免漏掉 pin。
func gxdeConfigRoots() []string {
	homeRoot := filepath.Join(basedir.GetUserHomeDir(), ".config", "GXDE")
	xdgRoot := filepath.Join(basedir.GetUserConfigDir(), "GXDE")
	if homeRoot == xdgRoot {
		return []string{homeRoot}
	}
	return []string{homeRoot, xdgRoot}
}

func readDynamicWallpaperPath(filename string) string {
	data, err := ioutil.ReadFile(filename)
	if err != nil {
		return ""
	}
	return localWallpaperPath(string(data))
}

func readCategoryWallpaperPaths(filename string) []string {
	data, err := ioutil.ReadFile(filename)
	if err != nil {
		return nil
	}

	var root map[string]interface{}
	if err := json.Unmarshal(data, &root); err != nil {
		logger.Warningf("failed to parse categories config %q: %v", filename, err)
		return nil
	}
	items, ok := root["categories"].([]interface{})
	if !ok {
		return nil
	}

	var paths []string
	seen := make(map[string]struct{})
	for _, item := range items {
		category, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		rawPaths, ok := category["paths"].([]interface{})
		if !ok {
			continue
		}
		for _, rawPath := range rawPaths {
			pathValue, ok := rawPath.(string)
			if !ok {
				continue
			}
			local := localWallpaperPath(pathValue)
			if local == "" {
				continue
			}
			if _, ok := seen[local]; ok {
				continue
			}
			seen[local] = struct{}{}
			paths = append(paths, local)
		}
	}
	return paths
}

func collectPinnedWallpaperPaths(keepName string) []string {
	var pinned []string
	gs := gio.NewSettings(customWallpaperAppearanceSchema)
	if gs != nil {
		pinned = append(pinned, gs.GetStrv(customWallpaperBackgroundKey)...)
		gs.Unref()
	}
	for _, root := range gxdeConfigRoots() {
		pinned = append(pinned, readDynamicWallpaperPath(
			filepath.Join(root, "dde-file-manager", "dynamicWallpaper")))
		pinned = append(pinned, readCategoryWallpaperPaths(
			filepath.Join(root, "gxde-wallpaper-chooser", "categories.json"))...)
	}
	if keepName != "" {
		if filepath.IsAbs(keepName) {
			pinned = append(pinned, keepName)
		} else {
			pinned = append(pinned, filepath.Join(customWallpapersCacheDir, keepName))
		}
	}
	return pinned
}

func addPinnedPath(pins map[string]struct{}, raw string) {
	local := localWallpaperPath(raw)
	if local == "" {
		return
	}
	pins[local] = struct{}{}
	if resolved, err := filepath.EvalSymlinks(local); err == nil {
		pins[filepath.Clean(resolved)] = struct{}{}
	}
}

func isPinnedPath(pins map[string]struct{}, filename string) bool {
	if _, ok := pins[filepath.Clean(filename)]; ok {
		return true
	}
	if resolved, err := filepath.EvalSymlinks(filename); err == nil {
		_, ok := pins[filepath.Clean(resolved)]
		return ok
	}
	return false
}

func shrinkCache(cacheFileBaseName string) {
	pinned := collectPinnedWallpaperPaths(cacheFileBaseName)
	shrinkCustomWallpapersCache(customWallpapersCacheDir, pinned, customWallpapersLimit,
		os.Remove, customWallpaperDeleteCallback)
}

// shrinkCustomWallpapersCache 实现 custom wallpapers retention v1：
// 只管理 dir 顶层常规文件中的图片/视频；pinned 永不删除；其余按 mtime
// 从旧到新淘汰。pinned 数量达到或超过 limit 时不再保留任何非 pinned 文件。
func shrinkCustomWallpapersCache(dir string, pinned []string, limit int,
	remove func(string) error, onDelete func(string)) {
	if remove == nil {
		remove = os.Remove
	}

	pins := make(map[string]struct{}, len(pinned))
	for _, raw := range pinned {
		addPinnedPath(pins, raw)
	}

	fileInfos, err := ioutil.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Warning("failed to read custom wallpapers dir:", err)
		}
		return
	}

	type cacheEntry struct {
		name    string
		path    string
		modTime time.Time
	}
	var pinnedCount int
	var unpinned []cacheEntry
	for _, info := range fileInfos {
		if !info.Mode().IsRegular() || !isManagedWallpaperFile(info.Name()) {
			continue
		}
		fullPath := filepath.Join(dir, info.Name())
		if isPinnedPath(pins, fullPath) {
			pinnedCount++
			continue
		}
		unpinned = append(unpinned, cacheEntry{
			name:    info.Name(),
			path:    fullPath,
			modTime: info.ModTime(),
		})
	}

	maxUnpinned := limit - pinnedCount
	if maxUnpinned < 0 {
		maxUnpinned = 0
	}
	if len(unpinned) <= maxUnpinned {
		return
	}

	sort.Slice(unpinned, func(i, j int) bool {
		if !unpinned[i].modTime.Equal(unpinned[j].modTime) {
			return unpinned[i].modTime.Before(unpinned[j].modTime)
		}
		return unpinned[i].name < unpinned[j].name
	})

	deleteCount := len(unpinned) - maxUnpinned
	logger.Debugf("need delete %d custom wallpaper file(s)", deleteCount)
	for _, item := range unpinned[:deleteCount] {
		err := remove(item.path)
		if os.IsNotExist(err) {
			err = nil
		}
		if err != nil {
			logger.Warningf("failed to delete custom wallpaper %q: %v", item.path, err)
			continue
		}
		logger.Debug("delete custom wallpaper", item.name)
		if onDelete != nil {
			onDelete(item.path)
		}
	}
}
