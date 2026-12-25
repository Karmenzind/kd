package daemon

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Karmenzind/kd/internal/cache"
	"github.com/Karmenzind/kd/internal/run"
	"github.com/Karmenzind/kd/internal/update"
	"github.com/Karmenzind/kd/pkg"
	d "github.com/Karmenzind/kd/pkg/decorate"
	"github.com/Karmenzind/kd/pkg/ip"
	"go.uber.org/zap"
)

const (
	DATA_ZIP_URL_CN     = "https://gitee.com/void_kmz/kd/releases/download/v0.0.1/kd_data.zip"
	DATA_ZIP_URL_GLOBAL = "https://raw.githubusercontent.com/Karmenzind/static/main/kd/kd_data.zip"
)

var (
	dataZipCheckInterval = 3 * time.Second
	// After a failed round (download, invalid data or replacement) the next
	// one waits dataZipRetryDelay, doubled after every failure up to
	// dataZipRetryDelayMax, so a file the server keeps getting wrong is not
	// downloaded over and over.
	dataZipRetryDelay       = time.Minute
	dataZipRetryDelayMax    = 6 * time.Hour
	daemonJSONCheckInterval = 5 * time.Minute
	spamCleanupInterval     = 600 * time.Second
	updateCheckInterval     = 12 * time.Hour
	updateCheckRetryDelay   = 5 * time.Second

	// 清洗任务的启动延迟与失败重试间隔
	sanitizeStartDelay    = 30 * time.Second
	sanitizeRetryInterval = 6 * time.Hour
)

func InitCron(ctx context.Context, shutdown func()) {
	go cronCheckUpdate(ctx)
	go cronUpdateDataZip(ctx, shutdown)
	go cronDeleteSpam(ctx)
	go cronEnsureDaemonJsonFile(ctx)
	go cronSanitizeCache(ctx)
}

func cronEnsureDaemonJsonFile(ctx context.Context) {
	ticker := time.NewTicker(daemonJSONCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		di, err := GetDaemonInfoFromFile()
		if err == nil {
			if !daemonInfoOwnedBy(di, run.Info) {
				zap.S().Warn("Daemon runtime information belongs to another instance; leaving it untouched")
			}
			continue
		}
		zap.S().Warnf("Failed to get daemon info from file: %s", err)
		ping, pingErr := PingDaemon(DefaultAddress())
		if pingErr != nil || ping.PID != run.Info.PID {
			continue
		}
		if err := WriteDaemonInfo(GetDaemonInfoPath(), run.Info); err != nil {
			zap.S().Warnf("Failed to refresh daemon runtime information: %s", err)
			continue
		}
		d.EchoRun("Update daemon.json")
	}
}

func cronDeleteSpam(ctx context.Context) {
	ticker := time.NewTicker(spamCleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		zap.S().Debugf("Started clearing spam")
		p, err := pkg.GetExecutablePath()
		if err == nil {
			bakPath := p + ".update_backup"
			if pkg.IsPathExists(bakPath) {
				err = os.Remove(bakPath)
				if err != nil {
					zap.S().Warnf("Failed to remove %s: %s", bakPath, err)
				}
			}
		}
	}
}

func cronCheckUpdate(ctx context.Context) {
	ticker := time.NewTicker(updateCheckInterval)
	defer ticker.Stop()
	for {
		// TODO (k): <2024-01-01> 改成检查文件Stat来判断时长
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		for range 3 {
			tag, err := update.GetLatestTag()
			if err == nil {
				zap.S().Infof("Got latest tag: %q", tag)
				break
			}
			zap.S().Warnf("Failed to get latest tag: %s", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(updateCheckRetryDelay):
			}
		}

	}
}

func getZipDownloadUrl() string {
	if info, err := ip.GetIPInfo(); err == nil {
		zap.S().Infof("Got IP info: %+v", info)
		if !info.IsCN() {
			return DATA_ZIP_URL_GLOBAL
		}
	}
	return DATA_ZIP_URL_CN
}

func cronUpdateDataZip(ctx context.Context, shutdown func()) {
	ticker := time.NewTicker(dataZipCheckInterval)
	defer ticker.Stop()
	retryDelay := dataZipRetryDelay
	// backOff waits before the round after a failed one, and reports whether
	// the daemon is still running.
	backOff := func() bool {
		zap.S().Infof("Next data zip attempt in %s", retryDelay)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(retryDelay):
		}
		retryDelay = min(retryDelay*2, dataZipRetryDelayMax)
		return true
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		zap.S().Infof("Start check updating data zip")

		dbPath := filepath.Join(cache.CACHE_ROOT_PATH, cache.DB_FILENAME)
		tsFile := filepath.Join(cache.CACHE_RUN_PATH, "last_fetch_db")
		zipPath := filepath.Join(cache.CACHE_ROOT_PATH, "kd_data.zip")
		tempDBPath := dbPath + ".temp"

		if pkg.IsPathExists(tsFile) {
			zap.S().Infof("Found last update record. Nothing to do.")
			break
		}
		var need2Dl bool
		var mb int64
		if dbFileInfo, err := os.Stat(dbPath); err == nil {
			mb = dbFileInfo.Size() / 1024 / 1024
		} else {
			need2Dl = true
			zap.S().Warnf("Failed to inspect current database: %s", err)
		}
		zap.S().Debugf("Current db file size: %dMB", mb)

		if mb < 50 {
			if pkg.IsPathExists(zipPath) {
				// Reuse it: decompressing checks the archive's CRCs, and
				// ValidateDB checks the database, before anything is replaced.
				// A bad one is removed, so a later round downloads again.
				zap.S().Infof("Found zip file: %s", zipPath)
				need2Dl = false
			} else {
				need2Dl = true
				zap.S().Infof("Zip file not found. Will download later.")
			}
		}
		zap.S().Debugf("Need to dl: %v", need2Dl)
		var err error
		// if need to download
		if need2Dl {
			dlUrl := getZipDownloadUrl()
			zap.S().Infof("Download url: %s", dlUrl)
			if err = downloadDataZip(dlUrl, zipPath); err != nil {
				zap.S().Warnf("Failed to download zip file: %s", err)
				if !backOff() {
					return
				}
				continue
			}
		}
		if err = decompressDBZip(tempDBPath, zipPath); err == nil {
			zap.S().Infof("Decompressed DB zip file -> %s", tempDBPath)
			err = cache.ValidateDB(tempDBPath)
		}
		if err != nil {
			// The current database stays untouched.
			zap.S().Warnf("Failed: %s. Current invalid file will be removed.", err)
			removeInvalidDownload(zipPath, tempDBPath)
			if !backOff() {
				return
			}
			continue
		}

		err = applyTempDB(dbPath, tempDBPath)
		if err != nil {
			zap.S().Warnf("Failed: %s", err)
			if !backOff() {
				return
			}
			continue
		}

		// success
		os.WriteFile(tsFile, []byte(fmt.Sprint(time.Now().Unix())), os.ModePerm)

		// TODO 以消息通知形式
		zap.S().Info("DB文件发生改变，进程主动退出")
		fmt.Println("DB文件发生改变，进程主动退出")
		shutdown()
		return
		// TODO (k): <2023-12-15> 看情况删除
		// os.Remove(zipPath)
	}
}

// removeInvalidDownload removes an archive, and what was extracted from it,
// that cannot replace the database.
func removeInvalidDownload(zipPath, tempDBPath string) {
	if err := os.Remove(zipPath); err != nil && !os.IsNotExist(err) {
		zap.S().Warnf("Failed to remove invalid archive: %s", err)
	} else {
		zap.S().Infof("Removed invalid zip file")
	}
	if err := os.Remove(tempDBPath); err != nil && !os.IsNotExist(err) {
		zap.S().Warnf("Failed to remove %s: %s", tempDBPath, err)
	}
}

func downloadDataZip(url string, savePath string) (err error) {
	zap.S().Debugf("Start downloading %s", url)
	err = pkg.DownloadFile(savePath, url)
	if err != nil {
		zap.S().Warnf("Failed to download %s: %v", url, err)
		return
	}
	zap.S().Infof("Downloaded %s -> %s", url, savePath)
	return
}

func decompressDBZip(tempDBPath, zipPath string) (err error) {
	a, err := zip.OpenReader(zipPath)
	if err != nil {
		zap.S().Errorf("Failed to open archive %s: %s", zipPath, err)
		return err
	}
	defer a.Close()

	var f *zip.File
	for _, candidate := range a.File {
		if !candidate.FileInfo().IsDir() {
			f = candidate
			break
		}
	}
	if f == nil {
		return fmt.Errorf("archive %s contains no database file", zipPath)
	}
	dstFile, err := os.OpenFile(tempDBPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
	if err != nil {
		zap.S().Warnf("Failed to open file %s to write", tempDBPath, err)
		return
	}
	defer dstFile.Close()

	srcFile, err := f.Open()
	if err != nil {
		zap.S().Warnf("Failed to open file %s to read", f.Name, err)
		return
	}
	defer srcFile.Close()

	if _, err = io.Copy(dstFile, srcFile); err != nil {
		zap.S().Warnf("Failed to copy file %s to %s", f.Name, tempDBPath, err)
		return
	}
	return
}

// applyTempDB replaces the database with the validated one at tempDBPath and
// keeps the old one as a backup. On failure the old database is back in place.
// XXX 目前直接替换，后续可能需要插入的方式
func applyTempDB(dbPath, tempDBPath string) (err error) {
	now := time.Now()
	if runtime.GOOS == "windows" {
		// Windows cannot rename an open file. Reopen the database if the
		// replacement fails, so the daemon keeps serving the old one.
		cache.CloseDB()
		defer func() {
			if err != nil {
				if errOpen := cache.InitDB(); errOpen != nil {
					zap.S().Errorf("Failed to reopen %s: %s", dbPath, errOpen)
				}
			}
		}()
		zap.S().Info("Waiting for 3 sec...")
		time.Sleep(3 * time.Second)
	}
	backupPath := fmt.Sprintf("%s.backup.%d-%d-%d", dbPath, now.Year(), now.Month(), now.Day())
	err = os.Rename(dbPath, backupPath)
	if err != nil {
		zap.S().Errorf("Failed to backup %s: %s", dbPath, err)
		return err
	}
	zap.S().Info("Backup old dbfile -> ", backupPath)
	err = os.Rename(tempDBPath, dbPath)
	if err != nil {
		zap.S().Errorf("Failed to apply %s: %s", tempDBPath, err)
		if errBack := os.Rename(backupPath, dbPath); errBack != nil {
			zap.S().Errorf("Failed to restore %s from %s: %s", dbPath, backupPath, errBack)
		}
		return err
	}
	zap.S().Infof("Move %s -> %s", tempDBPath, dbPath)
	return nil
}

// cronSanitizeCache 清洗词库中残留的未规整文本。任务由meta表中的版本号把关，
// 正常情况下只在首次启动（以及整库被替换后）真正扫描一次，其余时候立即返回。
func cronSanitizeCache(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(sanitizeStartDelay):
	}

	ticker := time.NewTicker(sanitizeRetryInterval)
	defer ticker.Stop()
	for {
		report, err := cache.SanitizeLegacyRows(ctx)
		if err == nil {
			if report.Cleaned > 0 {
				d.EchoRun("已清洗%d条词库缓存", report.Cleaned)
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
		zap.S().Warnf("Failed to sanitize cached rows (scanned %d, cleaned %d): %s",
			report.Scanned, report.Cleaned, err)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
