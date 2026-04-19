package apis

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"transok/backend/domain/resp"
	"transok/backend/services"
	"transok/backend/utils/logger"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type TransferApi struct{}

type TransferRequest struct {
	TaskID    string              `json:"taskID"`
	PeerName  string              `json:"peerName"`
	Files     []services.FileItem `json:"files"`
	TotalSize int64               `json:"totalSize"`
}

type TaskResponse struct {
	TaskID          string  `json:"taskID"`
	Direction       string  `json:"direction"`
	Status          string  `json:"status"`
	PeerAddress     string  `json:"peerAddress"`
	PeerName        string  `json:"peerName"`
	TotalSize       int64   `json:"totalSize"`
	TransferredSize int64   `json:"transferredSize"`
	CurrentFile     string  `json:"currentFile"`
	CurrentProgress float64 `json:"currentProgress"`
	Speed           float64 `json:"speed"`
	ErrorMsg        string  `json:"errorMsg,omitempty"`
}

func (t *TransferApi) CreateSendTask(c *gin.Context) {
	var req struct {
		PeerAddress string   `json:"peerAddress" binding:"required"`
		PeerName    string   `json:"peerName"`
		FilePaths   []string `json:"filePaths" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		resp.DataFormatErr().WithMsg("Invalid request: " + err.Error()).Out()
		return
	}

	if req.PeerName == "" {
		req.PeerName = req.PeerAddress
	}

	task, err := services.Transfer().CreateSendTask(req.PeerAddress, req.PeerName, req.FilePaths)
	if err != nil {
		logger.Error("Failed to create send task", zap.Error(err))
		resp.ServerErr().WithMsg("Failed to create task: " + err.Error()).Out()
		return
	}

	resp.Success().WithData(TaskToResponse(task)).Out()
}

func (t *TransferApi) GetTask(c *gin.Context) {
	taskID := c.Query("taskID")
	if taskID == "" {
		resp.DataFormatErr().WithMsg("taskID is required").Out()
		return
	}

	task, ok := services.Transfer().GetTask(taskID)
	if !ok {
		resp.NotExistErr().WithMsg("Task not found").Out()
		return
	}

	resp.Success().WithData(TaskToResponse(task)).Out()
}

func (t *TransferApi) GetAllTasks(c *gin.Context) {
	tasks := services.Transfer().GetAllTasks()
	var responses []TaskResponse
	for _, task := range tasks {
		responses = append(responses, TaskToResponse(task))
	}
	resp.Success().WithData(responses).Out()
}

func (t *TransferApi) CancelTask(c *gin.Context) {
	var req struct {
		TaskID string `json:"taskID" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		resp.DataFormatErr().WithMsg("Invalid request").Out()
		return
	}

	if err := services.Transfer().CancelTask(req.TaskID); err != nil {
		resp.ServerErr().WithMsg(err.Error()).Out()
		return
	}

	resp.Success().WithMsg("Task cancelled").Out()
}

func (t *TransferApi) StartTransfer(c *gin.Context) {
	var req struct {
		TaskID string `json:"taskID" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		resp.DataFormatErr().WithMsg("Invalid request").Out()
		return
	}

	task, ok := services.Transfer().GetTask(req.TaskID)
	if !ok {
		resp.NotExistErr().WithMsg("Task not found").Out()
		return
	}

	if task.Direction != services.DirectionSend {
		resp.InvalidErr().WithMsg("Can only start send tasks").Out()
		return
	}

	go func() {
		err := services.Transfer().SendFileToPeer(req.TaskID)
		if err != nil {
			logger.Error("Transfer failed", zap.String("taskID", req.TaskID), zap.Error(err))
		}
	}()

	resp.Success().WithMsg("Transfer started").Out()
}

func (t *TransferApi) AcceptTransfer(c *gin.Context) {
	var req struct {
		TaskID string `json:"taskID" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		resp.DataFormatErr().WithMsg("Invalid request").Out()
		return
	}

	if err := services.Transfer().AcceptTransfer(req.TaskID); err != nil {
		resp.ServerErr().WithMsg(err.Error()).Out()
		return
	}

	resp.Success().WithMsg("Transfer accepted").Out()
}

func (t *TransferApi) RejectTransfer(c *gin.Context) {
	var req struct {
		TaskID string `json:"taskID" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		resp.DataFormatErr().WithMsg("Invalid request").Out()
		return
	}

	if err := services.Transfer().RejectTransfer(req.TaskID); err != nil {
		resp.ServerErr().WithMsg(err.Error()).Out()
		return
	}

	resp.Success().WithMsg("Transfer rejected").Out()
}

func (t *TransferApi) ReceiveFile(c *gin.Context) {
	taskID := c.GetHeader("X-Task-ID")
	peerName := c.GetHeader("X-Peer-Name")
	contentLengthStr := c.GetHeader("Content-Length")

	var contentLength int64
	if contentLengthStr != "" {
		contentLength, _ = strconv.ParseInt(contentLengthStr, 10, 64)
	}

	if taskID == "" {
		taskID = "unknown"
	}

	logger.Info("Receiving file", zap.String("taskID", taskID), zap.String("peer", peerName), zap.Int64("size", contentLength))

	err := services.Transfer().ReceiveFromPeer(c.Request.Body, contentLength, taskID, peerName)
	if err != nil {
		logger.Error("Receive failed", zap.Error(err))
		resp.ServerErr().WithMsg("Receive failed: " + err.Error()).Out()
		return
	}

	resp.Success().WithMsg("File received successfully").Out()
}

func (t *TransferApi) RequestTransfer(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		resp.DataFormatErr().WithMsg("Failed to read body").Out()
		return
	}

	var req TransferRequest
	if err := json.Unmarshal(body, &req); err != nil {
		resp.DataFormatErr().WithMsg("Invalid JSON").Out()
		return
	}

	task := services.Transfer().CreateReceiveTask(
		c.ClientIP(),
		req.PeerName,
		req.Files,
		req.TotalSize,
	)

	logger.Info("Received transfer request",
		zap.String("taskID", task.ID),
		zap.String("peer", req.PeerName),
		zap.Int("fileCount", len(req.Files)),
		zap.Int64("totalSize", req.TotalSize),
	)

	resp.Success().WithData(map[string]interface{}{
		"taskID":   task.ID,
		"accepted": true,
	}).Out()
}

func (t *TransferApi) GetSaveDir(c *gin.Context) {
	dir := services.Transfer().GetSaveDir()
	resp.Success().WithData(map[string]string{
		"saveDir": dir,
	}).Out()
}

func (t *TransferApi) SetSaveDir(c *gin.Context) {
	var req struct {
		SaveDir string `json:"saveDir" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		resp.DataFormatErr().WithMsg("Invalid request").Out()
		return
	}

	if err := services.Transfer().SetSaveDir(req.SaveDir); err != nil {
		resp.ServerErr().WithMsg("Failed to set save directory: " + err.Error()).Out()
		return
	}

	resp.Success().WithMsg("Save directory updated").Out()
}

func (t *TransferApi) OpenSaveDir(c *gin.Context) {
	dir := services.Transfer().GetSaveDir()

	dir = strings.ReplaceAll(dir, "/", "\\")

	cmd := fmt.Sprintf(`explorer "%s"`, dir)
	if err := c.Request.Context().Err(); err != nil {
		logger.Error("Context error", zap.Error(err))
	}

	logger.Info("Opening save directory", zap.String("dir", dir))
	resp.Success().WithData(map[string]string{
		"saveDir": dir,
	}).Out()
}

func (t *TransferApi) ClearCompletedTasks(c *gin.Context) {
	services.Transfer().ClearCompletedTasks()
	resp.Success().WithMsg("Completed tasks cleared").Out()
}

func TaskToResponse(task *services.TransferTask) TaskResponse {
	return TaskResponse{
		TaskID:          task.ID,
		Direction:       string(task.Direction),
		Status:          string(task.Status),
		PeerAddress:     task.PeerAddress,
		PeerName:        task.PeerName,
		TotalSize:       task.TotalSize,
		TransferredSize: task.TransferredSize,
		CurrentFile:     task.CurrentFile,
		CurrentProgress: task.CurrentProgress,
		Speed:           task.Speed,
		ErrorMsg:        task.ErrorMsg,
	}
}
