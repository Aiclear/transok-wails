package services

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type fileService struct {
	ctx context.Context
}

type FileInfo struct {
	Path  string
	Name  string
	Size  int64
	Type  string
	Text  string
	IsDir bool
}

var file *fileService
var fileOnce sync.Once

func File() *fileService {
	if file == nil {
		fileOnce.Do(func() {
			file = &fileService{}
		})
	}
	return file
}

func (c *fileService) Start(ctx context.Context) {
	c.ctx = ctx
}

/* Select multiple files */
func (c *fileService) SelectFiles() []string {
	files, err := runtime.OpenMultipleFilesDialog(c.ctx, runtime.OpenDialogOptions{
		Title: "Select File",
	})

	if err != nil {
		return nil
	}

	return files
}

/* Select a single directory */
func (c *fileService) SelectDirectory() string {
	dir, err := runtime.OpenDirectoryDialog(c.ctx, runtime.OpenDialogOptions{
		Title: "Select Directory",
	})

	if err != nil {
		return ""
	}

	return dir
}

func (c *fileService) calcDirSize(path string) int64 {
	var size int64
	filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	return size
}

/* Get FileInfo object by absolute file path */
func (c *fileService) GetFile(path string) *FileInfo {
	fileInfo, err := os.Stat(path)
	if err != nil {
		return nil
	}

	var size int64
	var fileType string

	if fileInfo.IsDir() {
		size = c.calcDirSize(path)
		fileType = "directory"
	} else {
		size = fileInfo.Size()
		fileType = strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	}

	return &FileInfo{
		Path:  path,
		Name:  fileInfo.Name(),
		Size:  size,
		Type:  fileType,
		IsDir: fileInfo.IsDir(),
	}
}

func (c *fileService) GetShareList() []FileInfo {
	storage := Storage()
	shareList, isExist := storage.Get("share-list")

	// Initialize an empty array
	result := make([]FileInfo, 0)

	if !isExist {
		storage.Set("share-list", result)
		return result
	}

	// Use json.Marshal and json.Unmarshal for type conversion
	if jsonData, err := json.Marshal(shareList); err == nil {
		json.Unmarshal(jsonData, &result)
	}

	validFiles := make([]FileInfo, 0)
	for _, file := range result {
		if file.Type == "pure-text" {
			validFiles = append(validFiles, file)
		}

		if _, err := os.Stat(file.Path); err == nil {
			validFiles = append(validFiles, file)
		}
	}

	storage.Set("share-list", validFiles)
	return validFiles
}
