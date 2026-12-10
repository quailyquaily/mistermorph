package daemonruntime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// An incognito topic is a conversation that leaves nothing behind. The store holds it and its
// tasks in memory only: none of their events reach the journal (which is also the record the
// agent's journal tools search), and they are in no snapshot and no topics projection, so a
// restart starts without them. Leaving the topic (DeleteTopic) takes it and its tasks out of
// memory, rather than marking it deleted. Other topics' tools do not see it: ListTopicsPage and a
// List across topics leave it out unless asked (IncludeIncognito).
//
// The one thing written is the list of the live incognito topics' IDs (incognitoTopicsFile), so
// that what a stopped process left elsewhere under those IDs (a context checkpoint, a workspace
// attachment) can be removed at the next start: LeftIncognitoTopicIDs.

const incognitoTopicsFile = "incognito_topics.json"

// ReserveIncognitoTopic says that the topic id, which does not exist yet, is to be incognito: the
// task that brings it into being (UpsertWithTrigger) makes it one. It reports false when the
// topic already exists, which then stays as it is.
func (s *ConsoleFileStore) ReserveIncognitoTopic(id string) (bool, error) {
	if s == nil {
		return false, nil
	}
	id = strings.TrimSpace(id)
	if id == "" || IsReservedTopicID(id) {
		return false, nil
	}
	unlock, err := s.lockShared()
	if err != nil {
		return false, err
	}
	defer unlock()
	if _, exists := s.topics[id]; exists {
		return false, nil
	}
	if s.incognito == nil {
		s.incognito = map[string]bool{}
	}
	s.incognito[id] = true
	s.saveIncognitoTopicIDsLocked()
	return true, nil
}

// TopicIncognito reports whether id is an incognito topic.
func (s *ConsoleFileStore) TopicIncognito(id string) bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.incognito[strings.TrimSpace(id)]
}

// LeftIncognitoTopicIDs returns, once, the incognito topics a stopped process left: they are
// gone from the store, and the caller removes what else was kept under their IDs.
func (s *ConsoleFileStore) LeftIncognitoTopicIDs() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	left := s.leftIncognito
	s.leftIncognito = nil
	return left
}

func (s *ConsoleFileStore) incognitoLocked(topicID string) bool {
	return s.incognito[strings.TrimSpace(topicID)]
}

// purgeIncognitoTopicLocked takes an incognito topic and every task of it out of memory.
func (s *ConsoleFileStore) purgeIncognitoTopicLocked(id string) {
	for taskID, item := range s.items {
		if strings.TrimSpace(item.TopicID) != id {
			continue
		}
		delete(s.items, taskID)
		delete(s.triggers, taskID)
		s.orderedIDs = removeOrderedTaskID(s.orderedIDs, taskID)
	}
	delete(s.orderedIDsByTopic, id)
	delete(s.topics, id)
	s.orderedTopicIDs = removeOrderedTopicID(s.orderedTopicIDs, id)
	delete(s.incognito, id)
	s.saveIncognitoTopicIDsLocked()
}

func (s *ConsoleFileStore) incognitoTopicsPath() string {
	if !s.persist || strings.TrimSpace(s.rootDir) == "" {
		return ""
	}
	return filepath.Join(s.rootDir, incognitoTopicsFile)
}

// saveIncognitoTopicIDsLocked is best effort: the list only serves the cleanup after a stop.
func (s *ConsoleFileStore) saveIncognitoTopicIDsLocked() {
	path := s.incognitoTopicsPath()
	if path == "" {
		return
	}
	if len(s.incognito) == 0 {
		_ = os.Remove(path)
		return
	}
	ids := make([]string, 0, len(s.incognito))
	for id := range s.incognito {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	data, err := json.Marshal(ids)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, data, 0o600)
}

// loadLeftIncognitoTopicIDsLocked reads and removes the list a stopped process left.
func (s *ConsoleFileStore) loadLeftIncognitoTopicIDsLocked() {
	path := s.incognitoTopicsPath()
	if path == "" || s.skipRecovery {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	_ = os.Remove(path)
	var ids []string
	if json.Unmarshal(data, &ids) != nil {
		return
	}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			s.leftIncognito = append(s.leftIncognito, id)
		}
	}
}
