package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
)

// AddonVersionInfo 插件版本信息
type AddonVersionInfo struct {
	Version          string `json:"version"`
	ReleaseDate      string `json:"releaseDate"`
	MinClientVersion string `json:"minClientVersion"`
	Changelog        string `json:"changelog"`
	DownloadURL      string `json:"downloadUrl"`
}

// AddonManifest 插件版本清单
type AddonManifest struct {
	Name           string             `json:"name"`
	Latest         string             `json:"latest"`
	LatestBeta     string             `json:"latestBeta,omitempty"`
	LatestByFlavor map[string]string  `json:"latestByFlavor,omitempty"`
	Versions       []AddonVersionInfo `json:"versions"`
}

// getAddonStoragePath 获取插件存储路径
func (s *Server) getAddonStoragePath() string {
	return filepath.Join(s.cfg.Storage.Path, "addons", "RPBox_Addon")
}

// loadManifest 加载版本清单
func (s *Server) loadManifest() (*AddonManifest, error) {
	storagePath := s.getAddonStoragePath()
	manifestPath := filepath.Join(storagePath, "manifest.json")

	fmt.Printf("[Addon] Storage path: %s\n", storagePath)
	fmt.Printf("[Addon] Manifest path: %s\n", manifestPath)

	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Printf("[Addon] Manifest file not found, returning default\n")
			// 返回默认清单
			return &AddonManifest{
				Name:     "RPBox_Addon",
				Latest:   "1.0.0",
				Versions: []AddonVersionInfo{},
			}, nil
		}
		fmt.Printf("[Addon] Failed to read manifest: %v\n", err)
		return nil, fmt.Errorf("failed to read manifest: %w", err)
	}

	fmt.Printf("[Addon] Read %d bytes from manifest\n", len(data))

	var manifest AddonManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		fmt.Printf("[Addon] Failed to unmarshal manifest: %v\n", err)
		return nil, fmt.Errorf("failed to unmarshal manifest: %w", err)
	}

	fmt.Printf("[Addon] Successfully loaded manifest: %s v%s\n", manifest.Name, manifest.Latest)
	return &manifest, nil
}

// Only explicitly opted-in clients get the dual-flavor beta build.
func (manifest *AddonManifest) selectChannel(channel string) {
	if channel != "beta" || manifest.LatestBeta == "" {
		return
	}
	if newer, ok := compareVersions(manifest.LatestBeta, manifest.Latest); !ok || newer <= 0 {
		return
	}
	manifest.Latest = manifest.LatestBeta
	if manifest.LatestByFlavor == nil {
		manifest.LatestByFlavor = map[string]string{}
	}
	manifest.LatestByFlavor["_forever_"] = manifest.LatestBeta
}

// getAddonManifest 获取完整版本清单
func (s *Server) getAddonManifest(c *gin.Context) {
	manifest, err := s.loadManifest()
	if err != nil {
		fmt.Printf("[Addon] API error: %v\n", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("failed to load manifest: %v", err)})
		return
	}
	manifest.selectChannel(c.Query("channel"))
	c.JSON(http.StatusOK, manifest)
}

// getAddonLatest 获取最新版本号
func (s *Server) getAddonLatest(c *gin.Context) {
	manifest, err := s.loadManifest()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load manifest"})
		return
	}

	manifest.selectChannel(c.Query("channel"))
	version := manifest.Latest
	switch c.Query("flavor") {
	case "", "_retail_":
	case "_forever_":
		version = manifest.LatestByFlavor["_forever_"]
		if version == "" {
			c.JSON(http.StatusNotFound, gin.H{"error": "no compatible RPBox addon for this game version"})
			return
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported game version"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"version":     version,
		"downloadUrl": fmt.Sprintf("/api/v1/addon/download/%s", version),
	})
}

// downloadAddon 下载指定版本插件
func (s *Server) downloadAddon(c *gin.Context) {
	version := c.Param("version")
	if version == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "version is required"})
		return
	}

	// 优先从 versions 目录下载，避免 latest.zip 版本滞后
	storagePath := s.getAddonStoragePath()
	zipPath := filepath.Join(storagePath, "versions", version+".zip")

	if _, err := os.Stat(zipPath); err != nil {
		// 如果找不到版本包，且请求的是最新版本，再回退到 latest.zip
		if os.IsNotExist(err) {
			manifest, _ := s.loadManifest()
			if manifest != nil && version == manifest.Latest {
				latestZip := filepath.Join(storagePath, "latest.zip")
				if _, latestErr := os.Stat(latestZip); latestErr == nil {
					zipPath = latestZip
				}
			}
		}
	}

	file, err := os.Open(zipPath)
	if err != nil {
		if os.IsNotExist(err) {
			c.JSON(http.StatusNotFound, gin.H{"error": "version not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read addon"})
		return
	}
	defer file.Close()

	stat, _ := file.Stat()
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=RPBox_Addon_%s.zip", version))
	c.Header("Content-Length", fmt.Sprintf("%d", stat.Size()))

	io.Copy(c.Writer, file)
}
