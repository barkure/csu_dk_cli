package state

import (
	"encoding/json"
	"os"
	"path/filepath"

	"csu_dk_cli/internal/zhxg"
)

type AccountState struct {
	Token   string             `json:"token,omitempty"`
	Casual  string             `json:"casual,omitempty"`
	Cookies []zhxg.SavedCookie `json:"cookies,omitempty"`
	JD      *float64           `json:"jd,omitempty"`
	WD      *float64           `json:"wd,omitempty"`
	DKDZ    string             `json:"dkdz,omitempty"`
	LX      string             `json:"lx,omitempty"`
	DKSJFW  string             `json:"dksjfw,omitempty"`
}

type fileData struct {
	LastUsername string                  `json:"last_username,omitempty"`
	Accounts     map[string]AccountState `json:"accounts,omitempty"`
}

type Store struct {
	Path string
}

func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "state.json"
	}
	return filepath.Join(home, ".csu_dk", "state.json")
}

func (s *Store) readAll() fileData {
	if s.Path == "" {
		return fileData{}
	}
	raw, err := os.ReadFile(s.Path)
	if err != nil {
		return fileData{}
	}
	var data fileData
	if err := json.Unmarshal(raw, &data); err != nil {
		return fileData{}
	}
	return data
}

func (s *Store) writeAll(data fileData) error {
	if s.Path == "" {
		return nil
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

func (s *Store) LastUsername() string {
	return s.readAll().LastUsername
}

func (s *Store) Load(username string) AccountState {
	data := s.readAll()
	if data.Accounts == nil {
		return AccountState{}
	}
	return data.Accounts[username]
}

func (s *Store) Save(username string, st AccountState) error {
	if s.Path == "" {
		return nil
	}
	data := s.readAll()
	if data.Accounts == nil {
		data.Accounts = map[string]AccountState{}
	}
	data.Accounts[username] = st
	data.LastUsername = username
	return s.writeAll(data)
}

func (s *Store) Clear(username string) bool {
	if s.Path == "" {
		return false
	}
	if _, err := os.Stat(s.Path); os.IsNotExist(err) {
		return false
	}
	if username == "" {
		return os.Remove(s.Path) == nil
	}
	data := s.readAll()
	if data.Accounts == nil {
		return false
	}
	if _, ok := data.Accounts[username]; !ok {
		return false
	}
	delete(data.Accounts, username)
	if data.LastUsername == username {
		data.LastUsername = ""
		for k := range data.Accounts {
			data.LastUsername = k
			break
		}
	}
	return s.writeAll(data) == nil
}
