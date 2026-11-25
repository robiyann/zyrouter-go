package auditlog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/config"
	"zyrouter/backend/internal/constants"
	"zyrouter/backend/internal/log"
)

const (
	// MaxFileSizeBytes is 50 Megabytes per log file.
	MaxFileSizeBytes int64 = 50 * 1024 * 1024
	// ChannelBufferSize allows non-blocking asynchronous log processing.
	ChannelBufferSize = 4096
	// MaxTrainingPayloadBytes keeps audit records useful for training without
	// allowing a single huge prompt/response to dominate the rolling log.
	MaxTrainingPayloadBytes = 64 * 1024
)

// AuditEntry is the internal transaction shape supplied by the router.
// Client identity fields describe the inbound caller; APIKey is the selected
// upstream provider credential and is retained separately for compatibility.
type AuditEntry struct {
	ID               string         `json:"id"`
	Timestamp        string         `json:"timestamp"`
	Endpoint         string         `json:"endpoint"`
	Provider         string         `json:"provider"`
	Model            string         `json:"model"`
	ConnectionID     string         `json:"connectionId"`
	APIKey           string         `json:"apiKey"`
	ClientAPIKey     string         `json:"clientApiKey,omitempty"`
	APIKeyID         string         `json:"apiKeyId,omitempty"`
	ClientIdentity   string         `json:"clientIdentity,omitempty"`
	ClientIP         string         `json:"clientIp,omitempty"`
	Status           string         `json:"status"`
	StatusCode       int            `json:"statusCode"`
	DurationMs       int64          `json:"durationMs"`
	TTFTMs           int64          `json:"ttftMs"`
	ClientRequest    HTTPPayload    `json:"clientRequest"`
	ProviderRequest  HTTPPayload    `json:"providerRequest"`
	ProviderResponse HTTPPayload    `json:"providerResponse"`
	ClientResponse   HTTPPayload    `json:"clientResponse"`
	Tokens           map[string]int `json:"tokens,omitempty"`
	Cost             float64        `json:"cost,omitempty"`
	Error            string         `json:"error,omitempty"`
}

// HTTPPayload is an internal capture shape; headers and URLs are never written
// to the compact audit JSONL record.
type HTTPPayload struct {
	URL     string            `json:"url,omitempty"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}

// Logger handles thread-safe, 50MB-rolling persistent logging without deleting historical files.
type Logger struct {
	mu           sync.Mutex
	logMu        sync.RWMutex
	overflowWG   sync.WaitGroup
	logDir       string
	currentFile  *os.File
	currentSize  int64
	currentDate  string
	currentIndex int
	entryChan    chan *AuditEntry
	doneChan     chan struct{}
	closed       bool
}

var (
	globalLogger *Logger
	once         sync.Once
)

// InitGlobalLogger initializes the singleton audit logger.
func InitGlobalLogger(customDir string) *Logger {
	once.Do(func() {
		dir := customDir
		if dir == "" {
			dataDir := config.ResolveDataDir()
			dir = filepath.Join(dataDir, "logs", "audit")
		}
		_ = os.MkdirAll(dir, constants.FilePermDir)

		l := &Logger{
			logDir:    dir,
			entryChan: make(chan *AuditEntry, ChannelBufferSize),
			doneChan:  make(chan struct{}),
		}

		if err := l.rotateLocked(); err != nil {
			log.Error("auditlog", "initial file creation failed", "error", err)
		}

		go l.worker()
		globalLogger = l
		log.Info("auditlog", "initialized rotating audit logger (max 50MB/file)", "dir", dir)
	})
	return globalLogger
}

func Get() *Logger {
	return InitGlobalLogger("")
}

// Log enqueues an unredacted audit entry asynchronously.
func (l *Logger) Log(entry *AuditEntry) {
	if l == nil || entry == nil {
		return
	}
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}

	l.logMu.RLock()
	defer l.logMu.RUnlock()
	if l.closed {
		return
	}
	select {
	case l.entryChan <- entry:
	default:
		// Process synchronously in a tracked goroutine when the buffer is full.
		l.overflowWG.Add(1)
		go func() {
			defer l.overflowWG.Done()
			l.writeEntry(entry)
		}()
	}
}

func (l *Logger) worker() {
	for entry := range l.entryChan {
		l.writeEntry(entry)
	}
	close(l.doneChan)
}

func (l *Logger) writeEntry(entry *AuditEntry) {
	data, err := json.Marshal(compactRecord(entry))
	if err != nil {
		return
	}
	data = append(data, '\n')
	entryLen := int64(len(data))

	l.mu.Lock()
	defer l.mu.Unlock()

	today := time.Now().UTC().Format("2006-01-02")
	if l.currentFile == nil || today != l.currentDate || (l.currentSize+entryLen) >= MaxFileSizeBytes {
		if err := l.rotateLocked(); err != nil {
			log.Error("auditlog", "rotate failed", "error", err)
			return
		}
	}

	if l.currentFile != nil {
		n, err := l.currentFile.Write(data)
		if err == nil {
			l.currentSize += int64(n)
		}
	}
}

// compactAuditRecord is the persisted training-oriented format. Upstream and
// inbound credentials remain masked. Human client identities are preserved,
// while a clientIdentity that came directly from the inbound key is masked too.
type compactAuditRecord struct {
	ID             string `json:"id"`
	Timestamp      string `json:"timestamp"`
	APIKey         string `json:"apiKey,omitempty"`
	ClientAPIKey   string `json:"clientApiKey,omitempty"`
	APIKeyID       string `json:"apiKeyId,omitempty"`
	ClientIdentity string `json:"clientIdentity,omitempty"`
	ClientIP       string `json:"clientIp,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Model          string `json:"model,omitempty"`
	Status         string `json:"status,omitempty"`
	StatusCode     int    `json:"statusCode,omitempty"`
	Request        string `json:"request,omitempty"`
	Response       string `json:"response,omitempty"`
}

func compactRecord(entry *AuditEntry) compactAuditRecord {
	if entry == nil {
		return compactAuditRecord{}
	}
	clientIdentity := entry.ClientIdentity
	if clientIdentity != "" && clientIdentity == entry.ClientAPIKey {
		clientIdentity = maskAPIKey(entry.ClientAPIKey)
	}
	request := entry.ClientRequest.Body
	response := entry.ProviderResponse.Body
	if response == "" {
		response = entry.ClientResponse.Body
	}
	return compactAuditRecord{
		ID:             entry.ID,
		Timestamp:      entry.Timestamp,
		APIKey:         maskAPIKey(entry.APIKey),
		ClientAPIKey:   maskAPIKey(entry.ClientAPIKey),
		APIKeyID:       entry.APIKeyID,
		ClientIdentity: clientIdentity,
		ClientIP:       entry.ClientIP,
		Provider:       entry.Provider,
		Model:          entry.Model,
		Status:         entry.Status,
		StatusCode:     entry.StatusCode,
		Request:        truncatePayload(redactPayload(request)),
		Response:       truncatePayload(redactPayload(response)),
	}
}

// redactPayload removes common credential fields before request/response
// bodies are persisted in the audit trail. Prompt text and normal application
// fields are preserved; only fields whose names clearly identify credentials
// are replaced.
func redactPayload(value string) string {
	if strings.TrimSpace(value) == "" {
		return value
	}
	var payload any
	if err := json.Unmarshal([]byte(value), &payload); err != nil {
		return value
	}
	redactValue(payload)
	encoded, err := json.Marshal(payload)
	if err != nil {
		return value
	}
	return string(encoded)
}

func redactValue(value any) {
	switch current := value.(type) {
	case map[string]any:
		for key, child := range current {
			if isSensitiveField(key) {
				current[key] = "[REDACTED]"
				continue
			}
			redactValue(child)
		}
	case []any:
		for _, child := range current {
			redactValue(child)
		}
	}
}

func isSensitiveField(key string) bool {
	clean := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(key), "-", "_"), " ", "_"))
	switch clean {
	case "api_key", "apikey", "authorization", "access_token", "accesstoken",
		"refresh_token", "refreshtoken", "client_secret", "clientsecret", "password",
		"secret", "token", "private_key", "privatekey":
		return true
	default:
		return false
	}
}

func maskAPIKey(value string) string {
	if len(value) <= 10 {
		return ""
	}
	return value[:7] + "..." + value[len(value)-4:]
}

func truncatePayload(value string) string {
	if len(value) <= MaxTrainingPayloadBytes {
		return value
	}
	return value[:MaxTrainingPayloadBytes] + "...[truncated]"
}

// rotateLocked finds the next sequential file index for today and opens it.
func (l *Logger) rotateLocked() error {
	if l.currentFile != nil {
		_ = l.currentFile.Sync()
		_ = l.currentFile.Close()
		l.currentFile = nil
	}

	today := time.Now().UTC().Format("2006-01-02")
	if today != l.currentDate {
		l.currentDate = today
		l.currentIndex = 1
	}

	// Scan directory to find the highest index for today
	for {
		filename := fmt.Sprintf("audit-%s-%04d.jsonl", l.currentDate, l.currentIndex)
		filePath := filepath.Join(l.logDir, filename)
		info, err := os.Stat(filePath)
		if os.IsNotExist(err) {
			// New file to create
			f, createErr := os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
			if createErr != nil {
				return createErr
			}
			l.currentFile = f
			l.currentSize = 0
			return nil
		} else if err == nil {
			if info.Size() < MaxFileSizeBytes {
				// Append to existing file that has not reached 50MB
				f, openErr := os.OpenFile(filePath, os.O_WRONLY|os.O_APPEND, 0644)
				if openErr != nil {
					return openErr
				}
				l.currentFile = f
				l.currentSize = info.Size()
				return nil
			}
			// Current index is full (>= 50MB), increment index and check next
			l.currentIndex++
		} else {
			return err
		}
	}
}

// LogFileInfo represents metadata about an audit log file.
type LogFileInfo struct {
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"sizeBytes"`
	SizeMB    string `json:"sizeMB"`
	ModTime   string `json:"modTime"`
	IsActive  bool   `json:"isActive"`
}

// ListLogFiles returns all historical audit log files ordered by newest first.
func (l *Logger) ListLogFiles() ([]LogFileInfo, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entries, err := os.ReadDir(l.logDir)
	if err != nil {
		return nil, err
	}

	var files []LogFileInfo
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.IsDir() || filepath.Ext(e.Name()) != ".jsonl" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}

		sizeMB := fmt.Sprintf("%.2f MB", float64(info.Size())/(1024*1024))
		isActive := false
		if l.currentFile != nil && filepath.Base(l.currentFile.Name()) == e.Name() {
			isActive = true
		}

		files = append(files, LogFileInfo{
			Filename:  e.Name(),
			SizeBytes: info.Size(),
			SizeMB:    sizeMB,
			ModTime:   info.ModTime().UTC().Format(time.RFC3339),
			IsActive:  isActive,
		})
	}
	return files, nil
}

// GetLogFilePath returns the absolute path to a specific audit log file.
func (l *Logger) GetLogFilePath(filename string) (string, error) {
	clean, err := validateLogFilename(filename)
	if err != nil {
		return "", err
	}
	fullPath := filepath.Join(l.logDir, clean)
	if _, err := os.Stat(fullPath); err != nil {
		return "", err
	}
	return fullPath, nil
}

// DeleteLogFile removes one audit file. If the file is currently active, the
// logger starts a fresh file before accepting the next queued entry.
func (l *Logger) DeleteLogFile(filename string) error {
	clean, err := validateLogFilename(filename)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	fullPath := filepath.Join(l.logDir, clean)
	info, err := os.Stat(fullPath)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("audit log path is a directory")
	}
	active := l.currentFile != nil && filepath.Base(l.currentFile.Name()) == clean
	if active {
		_ = l.currentFile.Sync()
		_ = l.currentFile.Close()
		l.currentFile = nil
		l.currentSize = 0
	}

	if err := os.Remove(fullPath); err != nil {
		if active {
			_ = l.rotateLocked()
		}
		return err
	}
	if active {
		l.currentIndex++
		if err := l.rotateLocked(); err != nil {
			return fmt.Errorf("reopen audit log after deletion: %w", err)
		}
	}
	return nil
}

// DeleteAllLogFiles removes every JSONL audit file and leaves a new empty
// active file so logging can continue without restarting the gateway.
func (l *Logger) DeleteAllLogFiles() (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entries, err := os.ReadDir(l.logDir)
	if err != nil {
		return 0, err
	}
	if l.currentFile != nil {
		_ = l.currentFile.Sync()
		_ = l.currentFile.Close()
		l.currentFile = nil
		l.currentSize = 0
	}

	deleted := 0
	var firstErr error
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".jsonl" {
			continue
		}
		if err := os.Remove(filepath.Join(l.logDir, entry.Name())); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		deleted++
	}

	l.currentDate = ""
	l.currentIndex = 0
	if err := l.rotateLocked(); err != nil {
		return deleted, err
	}
	return deleted, firstErr
}

func validateLogFilename(filename string) (string, error) {
	clean := filepath.Clean(filename)
	if filepath.Ext(clean) != ".jsonl" || filepath.Base(clean) != clean {
		return "", fmt.Errorf("invalid log filename")
	}
	return clean, nil
}

func (l *Logger) Close() {
	l.logMu.Lock()
	if l.closed {
		l.logMu.Unlock()
		return
	}
	l.closed = true
	close(l.entryChan)
	l.logMu.Unlock()

	<-l.doneChan
	l.overflowWG.Wait()

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.currentFile != nil {
		_ = l.currentFile.Sync()
		_ = l.currentFile.Close()
		l.currentFile = nil
	}
}
