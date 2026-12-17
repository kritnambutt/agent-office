package chrome

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Whose each tab is: a worker's id (or "terminal") for the tab its tools opened, kept in
// <data>/browser/tabs.json so a session that restarts finds its tab again and the harness can name
// the worker beside a tab.

var ownersMu sync.Mutex

func ownersFile(dataDir string) string { return filepath.Join(dataDir, "browser", "tabs.json") }

// Owners maps tab ids to whose they are.
func Owners(dataDir string) map[string]string {
	ownersMu.Lock()
	defer ownersMu.Unlock()
	return readOwners(dataDir)
}

func readOwners(dataDir string) map[string]string {
	m := map[string]string{}
	if b, err := os.ReadFile(ownersFile(dataDir)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// OwnedTab is the tab owner last had, or "".
func OwnedTab(dataDir, owner string) string {
	if owner == "" {
		return ""
	}
	for id, o := range Owners(dataDir) {
		if o == owner {
			return id
		}
	}
	return ""
}

// Own records tab as owner's, in place of any other tab it had.
func Own(dataDir, owner, tab string) error {
	if owner == "" {
		return nil
	}
	ownersMu.Lock()
	defer ownersMu.Unlock()
	m := readOwners(dataDir)
	for id, o := range m {
		if o == owner {
			delete(m, id)
		}
	}
	m[tab] = owner
	if len(m) > 200 { // tabs long closed: the list only needs the recent ones
		for id := range m {
			if id != tab && len(m) > 100 {
				delete(m, id)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(ownersFile(dataDir)), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(m)
	return os.WriteFile(ownersFile(dataDir), b, 0o600)
}
