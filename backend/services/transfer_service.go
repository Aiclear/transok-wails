package services

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goRuntime "runtime"
	"strings"
	"sync"
	"time"

	"transok/backend/utils/logger"

	"github.com/google/uuid"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"go.uber.org/zap"
)

type TransferStatus string

const (
	StatusPending    TransferStatus = "pending"
	StatusAccepted   TransferStatus = "accepted"
	StatusRejected   TransferStatus = "rejected"
	StatusTransferring TransferStatus = "transferring"
	StatusCompleted  TransferStatus = "completed"
	StatusFailed     TransferStatus = "failed"
	StatusCancelled  TransferStatus = "cancelled"
)

type TransferDirection string

const (
	DirectionSend    TransferDirection = "send"
	DirectionReceive TransferDirection = "receive"
)

type FileItem struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	IsDir    bool   `json:"isDir"`
	RelPath  string `json:"relPath"`
}

type TransferTask struct {
	ID              string            `json:"id"`
	Direction       TransferDirection `json:"direction"`
	Status          TransferStatus    `json:"status"`
	PeerAddress     string            `json:"peerAddress"`
	PeerName        string            `json:"peerName"`
	Files           []FileItem        `json:"files"`
	TotalSize       int64             `json:"totalSize"`
	TransferredSize int64             `json:"transferredSize"`
	CurrentFile     string            `json:"currentFile"`
	CurrentProgress float64           `json:"currentProgress"`
	StartTime       time.Time         `json:"startTime"`
	EndTime         time.Time         `json:"endTime"`
	ErrorMsg        string            `json:"errorMsg"`
	Speed           float64           `json:"speed"`
	ZipPath         string            `json:"-"`
	Cancel          context.CancelFunc `json:"-"`
}

type TransferService struct {
	ctx        context.Context
	tasks      map[string]*TransferTask
	tasksMu    sync.RWMutex
	activeTask *TransferTask
}

var transferService *TransferService
var transferOnce sync.Once

func Transfer() *TransferService {
	if transferService == nil {
		transferOnce.Do(func() {
			transferService = &TransferService{
				tasks: make(map[string]*TransferTask),
			}
		})
	}
	return transferService
}

func (s *TransferService) Start(ctx context.Context) {
	s.ctx = ctx
}

func (s *TransferService) GetSaveDir() string {
	storage := Storage()
	if saveDir, ok := storage.Get("save-dir"); ok && saveDir != "" {
		return saveDir.(string)
	}
	return filepath.Join(os.Getenv("USERPROFILE"), "Downloads", "Transok")
}

func (s *TransferService) SetSaveDir(dir string) error {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("failed to create directory: %v", err)
		}
	}
	return Storage().Set("save-dir", dir)
}

func (s *TransferService) CreateSendTask(peerAddress string, peerName string, filePaths []string) (*TransferTask, error) {
	var files []FileItem
	var totalSize int64

	for _, filePath := range filePaths {
		info, err := os.Stat(filePath)
		if err != nil {
			logger.Error("Failed to get file info", zap.String("path", filePath), zap.Error(err))
			continue
		}

		if info.IsDir() {
			dirFiles, dirSize, err := s.scanDirectory(filePath, "")
			if err != nil {
				return nil, err
			}
			files = append(files, FileItem{
				Name:    info.Name(),
				Path:    filePath,
				Size:    dirSize,
				IsDir:   true,
				RelPath: "",
			})
			files = append(files, dirFiles...)
			totalSize += dirSize
		} else {
			files = append(files, FileItem{
				Name:    info.Name(),
				Path:    filePath,
				Size:    info.Size(),
				IsDir:   false,
				RelPath: "",
			})
			totalSize += info.Size()
		}
	}

	task := &TransferTask{
		ID:              uuid.New().String(),
		Direction:       DirectionSend,
		Status:          StatusPending,
		PeerAddress:     peerAddress,
		PeerName:        peerName,
		Files:           files,
		TotalSize:       totalSize,
		TransferredSize: 0,
		StartTime:       time.Now(),
	}

	s.tasksMu.Lock()
	s.tasks[task.ID] = task
	s.tasksMu.Unlock()

	logger.Info("Created send task", zap.String("taskID", task.ID), zap.String("peer", peerAddress))
	return task, nil
}

func (s *TransferService) scanDirectory(dirPath string, baseRelPath string) ([]FileItem, int64, error) {
	var files []FileItem
	var totalSize int64

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, 0, err
	}

	for _, entry := range entries {
		fullPath := filepath.Join(dirPath, entry.Name())
		relPath := filepath.Join(baseRelPath, entry.Name())

		info, err := entry.Info()
		if err != nil {
			continue
		}

		if entry.IsDir() {
			subFiles, subSize, err := s.scanDirectory(fullPath, relPath)
			if err != nil {
				continue
			}
			files = append(files, FileItem{
				Name:    entry.Name(),
				Path:    fullPath,
				Size:    subSize,
				IsDir:   true,
				RelPath: relPath,
			})
			files = append(files, subFiles...)
			totalSize += subSize
		} else {
			files = append(files, FileItem{
				Name:    entry.Name(),
				Path:    fullPath,
				Size:    info.Size(),
				IsDir:   false,
				RelPath: relPath,
			})
			totalSize += info.Size()
		}
	}

	return files, totalSize, nil
}

func (s *TransferService) CreateReceiveTask(peerAddress string, peerName string, files []FileItem, totalSize int64) *TransferTask {
	task := &TransferTask{
		ID:              uuid.New().String(),
		Direction:       DirectionReceive,
		Status:          StatusPending,
		PeerAddress:     peerAddress,
		PeerName:        peerName,
		Files:           files,
		TotalSize:       totalSize,
		TransferredSize: 0,
		StartTime:       time.Now(),
	}

	s.tasksMu.Lock()
	s.tasks[task.ID] = task
	s.tasksMu.Unlock()

	logger.Info("Created receive task", zap.String("taskID", task.ID), zap.String("peer", peerAddress))
	return task
}

func (s *TransferService) GetTask(taskID string) (*TransferTask, bool) {
	s.tasksMu.RLock()
	defer s.tasksMu.RUnlock()
	task, ok := s.tasks[taskID]
	return task, ok
}

func (s *TransferService) GetAllTasks() []*TransferTask {
	s.tasksMu.RLock()
	defer s.tasksMu.RUnlock()

	tasks := make([]*TransferTask, 0, len(s.tasks))
	for _, task := range s.tasks {
		tasks = append(tasks, task)
	}
	return tasks
}

func (s *TransferService) UpdateTaskStatus(taskID string, status TransferStatus) error {
	s.tasksMu.Lock()
	defer s.tasksMu.Unlock()

	task, ok := s.tasks[taskID]
	if !ok {
		return fmt.Errorf("task not found: %s", taskID)
	}

	task.Status = status
	if status == StatusCompleted || status == StatusFailed || status == StatusCancelled {
		task.EndTime = time.Now()
	}

	logger.Info("Task status updated", zap.String("taskID", taskID), zap.String("status", string(status)))
	return nil
}

func (s *TransferService) UpdateProgress(taskID string, transferred int64, currentFile string, progress float64) {
	s.tasksMu.Lock()
	defer s.tasksMu.Unlock()

	task, ok := s.tasks[taskID]
	if !ok {
		return
	}

	task.TransferredSize = transferred
	task.CurrentFile = currentFile
	task.CurrentProgress = progress

	if task.TotalSize > 0 {
		elapsed := time.Since(task.StartTime).Seconds()
		if elapsed > 0 {
			task.Speed = float64(transferred) / elapsed
		}
	}
}

func (s *TransferService) CancelTask(taskID string) error {
	s.tasksMu.Lock()
	task, ok := s.tasks[taskID]
	s.tasksMu.Unlock()

	if !ok {
		return fmt.Errorf("task not found: %s", taskID)
	}

	if task.Cancel != nil {
		task.Cancel()
	}

	if task.ZipPath != "" {
		os.Remove(task.ZipPath)
	}

	return s.UpdateTaskStatus(taskID, StatusCancelled)
}

func (s *TransferService) CreateZipForTask(taskID string) (string, error) {
	task, ok := s.GetTask(taskID)
	if !ok {
		return "", fmt.Errorf("task not found: %s", taskID)
	}

	tempDir := os.TempDir()
	zipPath := filepath.Join(tempDir, fmt.Sprintf("transok_%s.zip", taskID))

	zipFile, err := os.Create(zipPath)
	if err != nil {
		return "", err
	}
	defer zipFile.Close()

	zipWriter := zip.NewWriter(zipFile)
	defer zipWriter.Close()

	for _, file := range task.Files {
		if file.IsDir {
			continue
		}

		var zipPath string
		if file.RelPath != "" {
			zipPath = file.RelPath
		} else {
			zipPath = file.Name
		}

		err := s.addFileToZip(zipWriter, file.Path, zipPath)
		if err != nil {
			os.Remove(zipPath)
			return "", err
		}
	}

	task.ZipPath = zipPath
	return zipPath, nil
}

func (s *TransferService) addFileToZip(zipWriter *zip.Writer, filePath string, zipPath string) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return err
	}

	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}

	header.Name = zipPath
	header.Method = zip.Deflate

	writer, err := zipWriter.CreateHeader(header)
	if err != nil {
		return err
	}

	_, err = io.Copy(writer, file)
	return err
}

func (s *TransferService) ExtractZip(zipPath string, destDir string, taskID string) error {
	task, ok := s.GetTask(taskID)
	if !ok {
		return fmt.Errorf("task not found: %s", taskID)
	}

	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer reader.Close()

	var totalSize int64
	for _, f := range reader.File {
		totalSize += f.FileInfo().Size()
	}

	var extractedSize int64

	for _, f := range reader.File {
		select {
		case <-s.ctx.Done():
			return context.Canceled
		default:
		}

		fileInfo := f.FileInfo()
		destPath := filepath.Join(destDir, f.Name)

		if fileInfo.IsDir() {
			if err := os.MkdirAll(destPath, 0755); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return err
		}

		destFile, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fileInfo.Mode())
		if err != nil {
			return err
		}

		srcFile, err := f.Open()
		if err != nil {
			destFile.Close()
			return err
		}

		buffer := make([]byte, 64*1024)
		fileExtracted := int64(0)
		for {
			n, err := srcFile.Read(buffer)
			if n > 0 {
				_, writeErr := destFile.Write(buffer[:n])
				if writeErr != nil {
					srcFile.Close()
					destFile.Close()
					return writeErr
				}
				fileExtracted += int64(n)
				extractedSize += int64(n)

				var progress float64
				if totalSize > 0 {
					progress = float64(extractedSize) / float64(totalSize) * 100
				}
				s.UpdateProgress(taskID, extractedSize, f.Name, progress)
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				srcFile.Close()
				destFile.Close()
				return err
			}
		}

		srcFile.Close()
		destFile.Close()
	}

	return nil
}

func (s *TransferService) SendFileToPeer(taskID string) error {
	task, ok := s.GetTask(taskID)
	if !ok {
		return fmt.Errorf("task not found: %s", taskID)
	}

	if err := s.UpdateTaskStatus(taskID, StatusTransferring); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(s.ctx)
	task.Cancel = cancel
	defer cancel()

	zipPath, err := s.CreateZipForTask(taskID)
	if err != nil {
		task.ErrorMsg = err.Error()
		s.UpdateTaskStatus(taskID, StatusFailed)
		return err
	}

	file, err := os.Open(zipPath)
	if err != nil {
		task.ErrorMsg = err.Error()
		s.UpdateTaskStatus(taskID, StatusFailed)
		return err
	}
	defer file.Close()

	fileInfo, err := file.Stat()
	if err != nil {
		task.ErrorMsg = err.Error()
		s.UpdateTaskStatus(taskID, StatusFailed)
		return err
	}

	url := fmt.Sprintf("http://%s/api/transfer/receive", task.PeerAddress)

	pr, pw := io.Pipe()
	defer pr.Close()

	go func() {
		defer pw.Close()
		buffer := make([]byte, 64*1024)
		var transferred int64

		for {
			select {
			case <-ctx.Done():
				return
			default:
			}

			n, err := file.Read(buffer)
			if n > 0 {
				_, writeErr := pw.Write(buffer[:n])
				if writeErr != nil {
					return
				}
				transferred += int64(n)

				var progress float64
				if fileInfo.Size() > 0 {
					progress = float64(transferred) / float64(fileInfo.Size()) * 100
				}
				s.UpdateProgress(taskID, transferred, "Sending...", progress)
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				task.ErrorMsg = err.Error()
				return
			}
		}
	}()

	req, err := http.NewRequestWithContext(ctx, "POST", url, pr)
	if err != nil {
		task.ErrorMsg = err.Error()
		s.UpdateTaskStatus(taskID, StatusFailed)
		return err
	}

	req.Header.Set("Content-Type", "application/zip")
	req.Header.Set("X-Task-ID", taskID)
	req.Header.Set("X-Peer-Name", System().GetLocalIp(nil))
	req.ContentLength = fileInfo.Size()

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		task.ErrorMsg = err.Error()
		s.UpdateTaskStatus(taskID, StatusFailed)
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result map[string]interface{}
	json.Unmarshal(body, &result)

	if resp.StatusCode != http.StatusOK {
		errMsg := fmt.Sprintf("transfer failed: %s", resp.Status)
		if msg, ok := result["msg"].(string); ok {
			errMsg = msg
		}
		task.ErrorMsg = errMsg
		s.UpdateTaskStatus(taskID, StatusFailed)
		return fmt.Errorf(errMsg)
	}

	s.UpdateProgress(taskID, task.TotalSize, "Completed", 100)
	return s.UpdateTaskStatus(taskID, StatusCompleted)
}

func (s *TransferService) ReceiveFromPeer(reader io.Reader, contentLength int64, taskID string, peerName string) error {
	saveDir := s.GetSaveDir()
	if err := os.MkdirAll(saveDir, 0755); err != nil {
		return err
	}

	tempZip := filepath.Join(os.TempDir(), fmt.Sprintf("transok_recv_%s.zip", taskID))
	tempFile, err := os.Create(tempZip)
	if err != nil {
		return err
	}
	defer func() {
		tempFile.Close()
		os.Remove(tempZip)
	}()

	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()

	var received int64
	buffer := make([]byte, 64*1024)

	for {
		select {
		case <-ctx.Done():
			return context.Canceled
		default:
		}

		n, err := reader.Read(buffer)
		if n > 0 {
			_, writeErr := tempFile.Write(buffer[:n])
			if writeErr != nil {
				return writeErr
			}
			received += int64(n)

			var progress float64
			if contentLength > 0 {
				progress = float64(received) / float64(contentLength) * 100
			}
			s.UpdateProgress(taskID, received, "Receiving...", progress)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}

	tempFile.Close()

	task, ok := s.GetTask(taskID)
	if !ok {
		task = s.CreateReceiveTask("", peerName, nil, contentLength)
	}

	task.Status = StatusTransferring
	s.tasks[taskID] = task

	if err := s.ExtractZip(tempZip, saveDir, taskID); err != nil {
		task.ErrorMsg = err.Error()
		s.UpdateTaskStatus(taskID, StatusFailed)
		return err
	}

	s.UpdateProgress(taskID, task.TotalSize, "Completed", 100)
	return s.UpdateTaskStatus(taskID, StatusCompleted)
}

func (s *TransferService) RequestTransfer(peerAddress string, taskID string) error {
	task, ok := s.GetTask(taskID)
	if !ok {
		return fmt.Errorf("task not found: %s", taskID)
	}

	url := fmt.Sprintf("http://%s/api/transfer/request", peerAddress)

	filesJSON, _ := json.Marshal(task.Files)
	payload := map[string]interface{}{
		"taskID":    taskID,
		"peerName":  System().GetLocalIp(nil),
		"files":     task.Files,
		"totalSize": task.TotalSize,
	}

	jsonData, _ := json.Marshal(payload)

	resp, err := http.Post(url, "application/json", strings.NewReader(string(jsonData)))
	if err != nil {
		logger.Error("Failed to send transfer request", zap.Error(err))
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result map[string]interface{}
	json.Unmarshal(body, &result)

	if resp.StatusCode != http.StatusOK {
		errMsg := "transfer request failed"
		if msg, ok := result["msg"].(string); ok {
			errMsg = msg
		}
		return fmt.Errorf(errMsg)
	}

	if data, ok := result["data"].(map[string]interface{}); ok {
		if accepted, ok := data["accepted"].(bool); ok && accepted {
			task.Status = StatusAccepted
		} else {
			task.Status = StatusRejected
		}
	}

	logger.Info("Transfer request response", zap.String("taskID", taskID), zap.Any("response", result))
	return nil
}

func (s *TransferService) AcceptTransfer(taskID string) error {
	return s.UpdateTaskStatus(taskID, StatusAccepted)
}

func (s *TransferService) RejectTransfer(taskID string) error {
	return s.UpdateTaskStatus(taskID, StatusRejected)
}

func (s *TransferService) ClearCompletedTasks() {
	s.tasksMu.Lock()
	defer s.tasksMu.Unlock()

	for id, task := range s.tasks {
		if task.Status == StatusCompleted || task.Status == StatusFailed || task.Status == StatusCancelled || task.Status == StatusRejected {
			delete(s.tasks, id)
		}
	}
}

func (s *TransferService) SelectDirectory() string {
	dir, err := wailsRuntime.OpenDirectoryDialog(s.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Select Save Directory",
	})

	if err != nil {
		logger.Error("Failed to open directory dialog", zap.Error(err))
		return ""
	}

	return dir
}

func (s *TransferService) OpenDirectory(path string) error {
	if path == "" {
		path = s.GetSaveDir()
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := os.MkdirAll(path, 0755); err != nil {
			return err
		}
	}

	var cmd *exec.Cmd

	switch goRuntime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", path)
	case "darwin":
		cmd = exec.Command("open", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}

	return cmd.Start()
}

func (s *TransferService) UpdateSaveDir(dir string) error {
	return s.SetSaveDir(dir)
}

func (s *TransferService) GetCurrentSaveDir() string {
	return s.GetSaveDir()
}
