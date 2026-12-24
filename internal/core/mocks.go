package core

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// MockFileSystem is a thread-safe in-memory file system for testing.
type MockFileSystem struct {
	mu    sync.RWMutex
	files map[string][]byte
	perms map[string]fs.FileMode
	dirs  map[string]bool

	// Error injection
	ReadErr   error
	WriteErr  error
	StatErr   error
	MkdirErr  error
	RemoveErr error
}

// NewMockFileSystem creates a new MockFileSystem.
func NewMockFileSystem() *MockFileSystem {
	return &MockFileSystem{
		files: make(map[string][]byte),
		perms: make(map[string]fs.FileMode),
		dirs:  make(map[string]bool),
	}
}

func (m *MockFileSystem) ReadFile(ctx context.Context, path string) ([]byte, error) {
	// Check if context is cancelled
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.ReadErr != nil {
		return nil, m.ReadErr
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	data, ok := m.files[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return data, nil
}

func (m *MockFileSystem) WriteFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error {
	// Check if context is cancelled
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.WriteErr != nil {
		return m.WriteErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[path] = data
	m.perms[path] = perm
	return nil
}

func (m *MockFileSystem) Stat(ctx context.Context, path string) (fs.FileInfo, error) {
	// Check if context is cancelled
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.StatErr != nil {
		return nil, m.StatErr
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	if data, ok := m.files[path]; ok {
		return &mockFileInfo{name: path, size: int64(len(data)), isDir: false}, nil
	}
	if m.dirs[path] {
		return &mockFileInfo{name: path, size: 0, isDir: true}, nil
	}
	return nil, fs.ErrNotExist
}

func (m *MockFileSystem) MkdirAll(ctx context.Context, path string, perm fs.FileMode) error {
	// Check if context is cancelled
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.MkdirErr != nil {
		return m.MkdirErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dirs[path] = true
	return nil
}

func (m *MockFileSystem) Remove(ctx context.Context, path string) error {
	// Check if context is cancelled
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.RemoveErr != nil {
		return m.RemoveErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.files, path)
	delete(m.dirs, path)
	return nil
}

func (m *MockFileSystem) RemoveAll(ctx context.Context, path string) error {
	return m.Remove(ctx, path)
}

func (m *MockFileSystem) ReadDir(ctx context.Context, path string) ([]fs.DirEntry, error) {
	// Check if context is cancelled
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Build list of entries in this directory
	var entries []fs.DirEntry

	// Find all files and dirs under this path
	for filePath := range m.files {
		if filepath.Dir(filePath) == path {
			name := filepath.Base(filePath)
			entries = append(entries, &mockDirEntry{
				name:  name,
				isDir: false,
			})
		}
	}

	for dirPath := range m.dirs {
		if filepath.Dir(dirPath) == path {
			name := filepath.Base(dirPath)
			entries = append(entries, &mockDirEntry{
				name:  name,
				isDir: true,
			})
		}
	}

	return entries, nil
}

// SetFile sets a file's content (for test setup).
func (m *MockFileSystem) SetFile(path string, content []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[path] = content
}

// GetFile returns a file's content (for test assertions).
func (m *MockFileSystem) GetFile(path string) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	data, ok := m.files[path]
	return data, ok
}

// SetDir marks a directory as existing (for test setup).
func (m *MockFileSystem) SetDir(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dirs[path] = true
}

type mockFileInfo struct {
	name  string
	size  int64
	isDir bool
}

func (m *mockFileInfo) Name() string       { return m.name }
func (m *mockFileInfo) Size() int64        { return m.size }
func (m *mockFileInfo) Mode() fs.FileMode  { return PermPublicRead }
func (m *mockFileInfo) ModTime() time.Time { return time.Now() }
func (m *mockFileInfo) IsDir() bool        { return m.isDir }
func (m *mockFileInfo) Sys() any           { return nil }

type mockDirEntry struct {
	name  string
	isDir bool
}

func (m *mockDirEntry) Name() string      { return m.name }
func (m *mockDirEntry) IsDir() bool       { return m.isDir }
func (m *mockDirEntry) Type() fs.FileMode { return PermPublicRead }
func (m *mockDirEntry) Info() (fs.FileInfo, error) {
	return &mockFileInfo{name: m.name, isDir: m.isDir}, nil
}

// MockCommandExecutor is a mock command executor for testing.
type MockCommandExecutor struct {
	mu sync.Mutex

	// Responses maps "command args..." to output
	Responses map[string]string

	// Errors maps "command args..." to error
	Errors map[string]error

	// Calls records all command invocations
	Calls []CommandCall

	// DefaultOutput is returned if no specific response is set
	DefaultOutput string

	// DefaultError is returned if no specific error is set
	DefaultError error
}

// CommandCall records a command invocation.
type CommandCall struct {
	Dir     string
	Command string
	Args    []string
}

// NewMockCommandExecutor creates a new MockCommandExecutor.
func NewMockCommandExecutor() *MockCommandExecutor {
	return &MockCommandExecutor{
		Responses: make(map[string]string),
		Errors:    make(map[string]error),
	}
}

func (m *MockCommandExecutor) Run(ctx context.Context, dir string, command string, args ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.Calls = append(m.Calls, CommandCall{Dir: dir, Command: command, Args: args})

	var key strings.Builder
	key.WriteString(command)
	for _, arg := range args {
		key.WriteString(" " + arg)
	}

	if err, ok := m.Errors[key.String()]; ok {
		return err
	}
	return m.DefaultError
}

func (m *MockCommandExecutor) Output(ctx context.Context, dir string, command string, args ...string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.Calls = append(m.Calls, CommandCall{Dir: dir, Command: command, Args: args})

	var key strings.Builder
	key.WriteString(command)
	for _, arg := range args {
		key.WriteString(" " + arg)
	}

	if err, ok := m.Errors[key.String()]; ok {
		return "", err
	}

	if output, ok := m.Responses[key.String()]; ok {
		return output, nil
	}

	if m.DefaultError != nil {
		return "", m.DefaultError
	}

	return m.DefaultOutput, nil
}

// SetResponse sets the response for a command.
func (m *MockCommandExecutor) SetResponse(command string, output string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Responses[command] = output
}

// SetError sets an error for a command.
func (m *MockCommandExecutor) SetError(command string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Errors[command] = err
}

// MockGitClient is a mock git client for testing.
type MockGitClient struct {
	mu sync.Mutex

	TagOutput    string
	TagError     error
	CloneError   error
	PullError    error
	IsValidRepos map[string]bool
}

// NewMockGitClient creates a new MockGitClient.
func NewMockGitClient() *MockGitClient {
	return &MockGitClient{
		IsValidRepos: make(map[string]bool),
	}
}

func (m *MockGitClient) DescribeTags(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.TagError != nil {
		return "", m.TagError
	}
	return m.TagOutput, nil
}

func (m *MockGitClient) Clone(ctx context.Context, url string, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.CloneError != nil {
		return m.CloneError
	}
	m.IsValidRepos[path] = true
	return nil
}

func (m *MockGitClient) Pull(ctx context.Context, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.PullError
}

func (m *MockGitClient) IsValidRepo(path string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.IsValidRepos[path]
}

// MockGitTagOperations is a mock git tag operations for testing.
type MockGitTagOperations struct {
	mu sync.Mutex

	// Error responses for each operation
	CreateAnnotatedTagErr   error
	CreateLightweightTagErr error
	CreateSignedTagErr      error
	TagExistsErr            error
	GetLatestTagErr         error
	PushTagErr              error
	ListTagsErr             error
	DeleteTagErr            error
	DeleteRemoteTagErr      error

	// Response values
	TagExistsResult  bool
	GetLatestTagName string
	ListTagsResult   []string

	// Call tracking
	CreatedTags    []string
	PushedTags     []string
	DeletedTags    []string
	DeletedRemote  []string
	ListTagsCalled bool
}

// NewMockGitTagOperations creates a new MockGitTagOperations.
func NewMockGitTagOperations() *MockGitTagOperations {
	return &MockGitTagOperations{
		CreatedTags: make([]string, 0),
		PushedTags:  make([]string, 0),
		DeletedTags: make([]string, 0),
	}
}

func (m *MockGitTagOperations) CreateAnnotatedTag(ctx context.Context, name, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.CreateAnnotatedTagErr != nil {
		return m.CreateAnnotatedTagErr
	}
	m.CreatedTags = append(m.CreatedTags, name)
	return nil
}

func (m *MockGitTagOperations) CreateLightweightTag(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.CreateLightweightTagErr != nil {
		return m.CreateLightweightTagErr
	}
	m.CreatedTags = append(m.CreatedTags, name)
	return nil
}

func (m *MockGitTagOperations) CreateSignedTag(ctx context.Context, name, message, keyID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.CreateSignedTagErr != nil {
		return m.CreateSignedTagErr
	}
	m.CreatedTags = append(m.CreatedTags, name)
	return nil
}

func (m *MockGitTagOperations) TagExists(ctx context.Context, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.TagExistsErr != nil {
		return false, m.TagExistsErr
	}
	return m.TagExistsResult, nil
}

func (m *MockGitTagOperations) GetLatestTag(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.GetLatestTagErr != nil {
		return "", m.GetLatestTagErr
	}
	return m.GetLatestTagName, nil
}

func (m *MockGitTagOperations) PushTag(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.PushTagErr != nil {
		return m.PushTagErr
	}
	m.PushedTags = append(m.PushedTags, name)
	return nil
}

func (m *MockGitTagOperations) ListTags(ctx context.Context, pattern string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ListTagsCalled = true
	if m.ListTagsErr != nil {
		return nil, m.ListTagsErr
	}
	return m.ListTagsResult, nil
}

func (m *MockGitTagOperations) DeleteTag(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.DeleteTagErr != nil {
		return m.DeleteTagErr
	}
	m.DeletedTags = append(m.DeletedTags, name)
	return nil
}

func (m *MockGitTagOperations) DeleteRemoteTag(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.DeleteRemoteTagErr != nil {
		return m.DeleteRemoteTagErr
	}
	m.DeletedRemote = append(m.DeletedRemote, name)
	return nil
}

// MockGitCommitOperations is a mock git commit operations for testing.
type MockGitCommitOperations struct {
	mu sync.Mutex

	// Error responses for each operation
	StageFilesErr  error
	CommitErr      error
	GetModifiedErr error
	HasStagedErr   error

	// Response values
	ModifiedFiles []string
	NothingStaged bool
	HiddenFiles   []string
	IgnoredFiles  []string

	// Call tracking
	StagedFiles      []string
	CommitMessages   []string
	GetModifiedCalls int

	// StaleFiles are the files without the release version in the commit.
	StaleFiles []string
}

// NewMockGitCommitOperations creates a new MockGitCommitOperations.
func NewMockGitCommitOperations() *MockGitCommitOperations {
	return &MockGitCommitOperations{
		StagedFiles:    make([]string, 0),
		CommitMessages: make([]string, 0),
	}
}

func (m *MockGitCommitOperations) StageFile(ctx context.Context, path string) error {
	return m.StageFiles(ctx, path)
}

func (m *MockGitCommitOperations) StageFiles(ctx context.Context, files ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.StageFilesErr != nil {
		return m.StageFilesErr
	}
	m.StagedFiles = append(m.StagedFiles, files...)
	return nil
}

func (m *MockGitCommitOperations) Commit(ctx context.Context, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.CommitErr != nil {
		return m.CommitErr
	}
	m.CommitMessages = append(m.CommitMessages, message)
	return nil
}

func (m *MockGitCommitOperations) GetModifiedFiles(ctx context.Context, exclude ...string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.GetModifiedCalls++
	if m.GetModifiedErr != nil {
		return nil, m.GetModifiedErr
	}
	return m.ModifiedFiles, nil
}

func (m *MockGitCommitOperations) HidesChanges(ctx context.Context, path string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(m.HiddenFiles, path)
}

func (m *MockGitCommitOperations) IgnoresFile(ctx context.Context, path string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(m.IgnoredFiles, path)
}

func (m *MockGitCommitOperations) CheckCommittedVersion(ctx context.Context, path, version string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.Contains(m.StaleFiles, path) {
		return fmt.Errorf("the commit does not have version %q in %s", version, path)
	}
	return nil
}

func (m *MockGitCommitOperations) HasStagedChanges(ctx context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.HasStagedErr != nil {
		return false, m.HasStagedErr
	}
	return !m.NothingStaged, nil
}

// MockGitCommitReader is a mock git commit reader for testing.
type MockGitCommitReader struct {
	mu sync.Mutex

	// GetCommitsErr is the error to return from GetCommits.
	GetCommitsErr error

	// Commits is the list of commits to return.
	Commits []string

	// Calls tracks calls to GetCommits.
	Calls []struct{ Since, Until string }
}

// NewMockGitCommitReader creates a new MockGitCommitReader.
func NewMockGitCommitReader() *MockGitCommitReader {
	return &MockGitCommitReader{
		Commits: make([]string, 0),
		Calls:   make([]struct{ Since, Until string }, 0),
	}
}

func (m *MockGitCommitReader) GetCommits(since, until string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, struct{ Since, Until string }{since, until})
	if m.GetCommitsErr != nil {
		return nil, m.GetCommitsErr
	}
	return m.Commits, nil
}

// MockGitBranchReader is a mock git branch reader for testing.
type MockGitBranchReader struct {
	mu sync.Mutex

	// GetCurrentBranchErr is the error to return.
	GetCurrentBranchErr error

	// BranchName is the branch name to return.
	BranchName string
}

// NewMockGitBranchReader creates a new MockGitBranchReader.
func NewMockGitBranchReader() *MockGitBranchReader {
	return &MockGitBranchReader{
		BranchName: "main",
	}
}

func (m *MockGitBranchReader) GetCurrentBranch(_ context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.GetCurrentBranchErr != nil {
		return "", m.GetCurrentBranchErr
	}
	return m.BranchName, nil
}

// MockMarshaler is a mock marshaler for testing.
type MockMarshaler struct {
	mu sync.Mutex

	// MarshalErr is the error to return from Marshal.
	MarshalErr error

	// MarshalOutput is the output to return from Marshal.
	MarshalOutput []byte

	// UnmarshalErr is the error to return from Unmarshal.
	UnmarshalErr error

	// Calls tracks marshal calls.
	MarshalCalls []any
}

// NewMockMarshaler creates a new MockMarshaler.
func NewMockMarshaler() *MockMarshaler {
	return &MockMarshaler{
		MarshalCalls: make([]any, 0),
	}
}

func (m *MockMarshaler) Marshal(v any) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.MarshalCalls = append(m.MarshalCalls, v)
	if m.MarshalErr != nil {
		return nil, m.MarshalErr
	}
	return m.MarshalOutput, nil
}

func (m *MockMarshaler) Unmarshal(data []byte, v any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.UnmarshalErr
}

// MockUserDirProvider is a mock user directory provider for testing.
type MockUserDirProvider struct {
	mu sync.Mutex

	// HomeDirErr is the error to return from HomeDir.
	HomeDirErr error

	// HomeDirPath is the path to return from HomeDir.
	HomeDirPath string
}

// NewMockUserDirProvider creates a new MockUserDirProvider.
func NewMockUserDirProvider() *MockUserDirProvider {
	return &MockUserDirProvider{
		HomeDirPath: "/home/testuser",
	}
}

func (m *MockUserDirProvider) HomeDir() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.HomeDirErr != nil {
		return "", m.HomeDirErr
	}
	return m.HomeDirPath, nil
}

// MockFileCopier is a mock file copier for testing.
type MockFileCopier struct {
	mu sync.Mutex

	// CopyDirErr is the error to return from CopyDir.
	CopyDirErr error

	// CopyFileErr is the error to return from CopyFile.
	CopyFileErr error

	// CopyDirCalls tracks CopyDir calls.
	CopyDirCalls []struct{ Src, Dst string }

	// CopyFileCalls tracks CopyFile calls.
	CopyFileCalls []struct {
		Src, Dst string
		Perm     FileMode
	}
}

// NewMockFileCopier creates a new MockFileCopier.
func NewMockFileCopier() *MockFileCopier {
	return &MockFileCopier{
		CopyDirCalls: make([]struct{ Src, Dst string }, 0),
		CopyFileCalls: make([]struct {
			Src, Dst string
			Perm     FileMode
		}, 0),
	}
}

func (m *MockFileCopier) CopyDir(src, dst string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CopyDirCalls = append(m.CopyDirCalls, struct{ Src, Dst string }{src, dst})
	return m.CopyDirErr
}

func (m *MockFileCopier) CopyFile(src, dst string, perm FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CopyFileCalls = append(m.CopyFileCalls, struct {
		Src, Dst string
		Perm     FileMode
	}{src, dst, perm})
	return m.CopyFileErr
}
