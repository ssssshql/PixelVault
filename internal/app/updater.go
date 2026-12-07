package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Repo is the GitHub "owner/repo" slug used for update checks. It can be
// overridden at link time via -X gpix/internal/app.Repo=owner/repo.
var Repo = "ssssshql/PixelVault"

// UpdateInfo describes the latest GitHub release relative to the running build.
type UpdateInfo struct {
	Repo           string `json:"repo"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	ReleaseNotes   string `json:"releaseNotes,omitempty"`
	DownloadURL    string `json:"downloadUrl,omitempty"`
	AssetName      string `json:"assetName,omitempty"`
	AssetSize      int64  `json:"assetSize,omitempty"`
	HTMLURL        string `json:"htmlUrl,omitempty"`
}

// CheckUpdate queries GitHub Releases API for the latest version using the
// service's configured HTTP client (including any user proxy).
func (s *Service) CheckUpdate(ctx context.Context) (UpdateInfo, error) {
	info := UpdateInfo{
		Repo:           Repo,
		CurrentVersion: Version,
	}
	if Repo == "" || !strings.Contains(Repo, "/") {
		return info, errors.New("未配置 GitHub 仓库地址")
	}
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", Repo)
	req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "PixelVault-Updater")

	resp, err := s.client.DoRaw(req)
	if err != nil {
		return info, fmt.Errorf("检查更新失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return info, errors.New("仓库暂无 Release 发布")
	}
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("GitHub API 返回状态码 %d", resp.StatusCode)
	}

	var rel struct {
		TagName string `json:"tag_name"`
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
		Assets  []struct {
			Name               string `json:"name"`
			Size               int64  `json:"size"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return info, err
	}

	info.LatestVersion = rel.TagName
	info.ReleaseNotes = strings.TrimSpace(rel.Body)
	info.HTMLURL = rel.HTMLURL
	info.HasUpdate = isNewerVersion(rel.TagName, Version)

	for _, a := range rel.Assets {
		lower := strings.ToLower(a.Name)
		if strings.HasSuffix(lower, ".exe") {
			info.AssetName = a.Name
			info.AssetSize = a.Size
			info.DownloadURL = a.BrowserDownloadURL
			if strings.Contains(lower, "amd64") {
				break
			}
		}
	}
	return info, nil
}

// ApplyUpdate downloads the new Windows executable beside the running binary
// and schedules a self-replacing restart script. The caller should quit right after.
func (s *Service) ApplyUpdate(ctx context.Context, downloadURL string) error {
	if runtime.GOOS != "windows" {
		return errors.New("自动覆盖更新仅支持 Windows")
	}
	if !strings.HasPrefix(downloadURL, "https://") {
		return errors.New("无效的更新下载地址")
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	exePath, err = filepath.Abs(exePath)
	if err != nil {
		return err
	}

	var resp *http.Response
	curURL := downloadURL
	for hop := 0; hop < 6; hop++ {
		req, rerr := http.NewRequestWithContext(ctx, "GET", curURL, nil)
		if rerr != nil {
			return rerr
		}
		req.Header.Set("User-Agent", "PixelVault-Updater")
		resp, err = s.client.DoRaw(req)
		if err != nil {
			return fmt.Errorf("下载更新失败: %w", err)
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc := resp.Header.Get("Location")
			resp.Body.Close()
			if loc == "" {
				return fmt.Errorf("下载更新失败: HTTP %d 缺少 Location", resp.StatusCode)
			}
			curURL = loc
			continue
		}
		break
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载更新失败: HTTP %d", resp.StatusCode)
	}

	newPath := exePath + ".new"
	f, err := os.OpenFile(newPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("创建更新临时文件失败: %w", err)
	}
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, 200<<20))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n < (1<<20) {
		os.Remove(newPath)
		if copyErr != nil {
			return fmt.Errorf("写入更新文件失败: %w", copyErr)
		}
		if closeErr != nil {
			return closeErr
		}
		return errors.New("下载的更新包大小异常")
	}

	batPath := filepath.Join(os.TempDir(), fmt.Sprintf("pixelvault-update-%d.bat", time.Now().UnixNano()))
	script := strings.Join([]string{
		"@echo off",
		"setlocal",
		"set /a tries=0",
		"ping -n 2 127.0.0.1 >nul",
		":retry",
		fmt.Sprintf(`move /y "%s" "%s" >nul 2>&1`, newPath, exePath),
		"if errorlevel 1 (",
		"  set /a tries+=1",
		"  if %tries% lss 30 (",
		"    ping -n 2 127.0.0.1 >nul",
		"    goto retry",
		"  )",
		"  goto cleanup",
		")",
		fmt.Sprintf(`start "" "%s"`, exePath),
		":cleanup",
		`(goto) 2>nul & del "%~f0"`,
		"",
	}, "\r\n")
	if err := os.WriteFile(batPath, []byte(script), 0o600); err != nil {
		os.Remove(newPath)
		return err
	}

	cmd := exec.Command("cmd.exe", "/c", batPath)
	configureHiddenCmd(cmd)
	if err := cmd.Start(); err != nil {
		os.Remove(newPath)
		os.Remove(batPath)
		return fmt.Errorf("启动更新脚本失败: %w", err)
	}
	return nil
}

func isNewerVersion(latest, current string) bool {
	if current == "" || current == "dev" {
		return latest != ""
	}
	lParts := parseSemver(latest)
	cParts := parseSemver(current)
	for i := 0; i < 3; i++ {
		if lParts[i] > cParts[i] {
			return true
		}
		if lParts[i] < cParts[i] {
			return false
		}
	}
	return false
}

func parseSemver(v string) [3]int {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		out[i], _ = strconv.Atoi(parts[i])
	}
	return out
}
