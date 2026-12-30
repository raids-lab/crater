package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// AuthInfo represents a saved set of credentials.
// Tokens are persisted in state.json and must be stripped before command output.
type AuthInfo struct {
	PlatformURL  string `json:"platform_url"`
	Username     string `json:"username"`
	Method       string `json:"method"` // ldap | normal | browser
	UserID       int    `json:"user_id"`
	Nickname     string `json:"nickname"`
	Role         string `json:"role"` // 默认角色
	Token        string `json:"token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// ActiveContext 当前激活的认证环境
type ActiveContext struct {
	PlatformURL string `json:"platform_url"`
	Username    string `json:"username"`
	Method      string `json:"method"`
}

// State 存储在 state.json 中的完整结构
type State struct {
	AuthInfos     []AuthInfo    `json:"auth_infos"`
	ActiveContext ActiveContext `json:"active_context"`
	Language      string        `json:"language"` // en | zh-CN
}

// Manager manages reading/writing state.json.
type Manager struct {
	Path  string
	State State
}

func NewManager() (*Manager, error) {
	m, err := newManager()
	if err != nil {
		return nil, err
	}
	if err := m.Load(); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return m, nil
}

func newManager() (*Manager, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get user config dir: %w", err)
	}

	return &Manager{Path: filepath.Join(configDir, "crater", "state.json")}, nil
}

// Update serializes read-modify-write transactions across CLI processes.
func Update(change func(*State) error) error {
	m, err := newManager()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.Path), 0755); err != nil {
		return err
	}
	lock, err := os.OpenFile(m.Path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockStateFile(lock); err != nil {
		return err
	}
	if err := m.Load(); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := change(&m.State); err != nil {
		return err
	}
	return m.Save()
}

func (m *Manager) Load() error {
	data, err := os.ReadFile(m.Path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &m.State)
}

func (m *Manager) Save() error {
	data, err := json.MarshalIndent(m.State, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.Path), 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(m.Path), ".state-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary state file: %w", err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return fmt.Errorf("failed to write state file: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("failed to sync state file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("failed to close state file: %w", err)
	}
	if err := os.Rename(file.Name(), m.Path); err != nil {
		return fmt.Errorf("failed to replace state file: %w", err)
	}
	return nil
}
