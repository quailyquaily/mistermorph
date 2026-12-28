package daemonruntime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/pagination"
	"github.com/quailyquaily/mistermorph/internal/startupprofile"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/topicproj"
)

const (
	legacyConsoleTopicFileVersion = 1
	legacyConsoleTaskLogDirName   = "log"
	legacyConsoleHeartbeatTopicID = "_heartbeat"
	legacyConsoleHeartbeatTitle   = "Heartbeat"
)

var (
	ErrTopicTitleChanged = errors.New("topic was renamed or deleted during generation")
	ErrTopicTitleBusy    = errors.New("topic name generation is already in progress")
	ErrTopicNotFound     = errors.New("topic not found")
	// ErrMessageNotFound: the message an edit names is not (or no longer) in that topic, such as
	// one an earlier edit already replaced.
	ErrMessageNotFound = errors.New("message not found in this topic")
	// ErrTopicRunning: a message of a topic is edited only while nothing in it runs or waits.
	ErrTopicRunning = errors.New("a reply in this topic is still under way; wait for it to finish or stop it before editing a message")
)

type ConsoleFileStoreOptions struct {
	Context context.Context
	// OnTaskUpdate observes committed local writes, never journal replay or recovery, with the
	// trigger the task was recorded with (empty when it has none).
	// It runs under the store lock and must not block or call back into the store.
	OnTaskUpdate func(previous, next TaskInfo, trigger TaskTrigger)
	RootDir      string
	// Target names the runtime whose journal records the store reads and writes. Empty means
	// "console"; an embedding program serving its own runtime API uses its own target.
	Target     string
	Persist    bool
	Journal    *domainjournal.Journal
	JournalDir string
	// Local chat reads shared history without recovering another runtime's jobs.
	SkipRecovery bool
	// TopicsProjectionPath optionally receives a lightweight topics
	// projection after every topic mutation so local clients can read it
	// without a runtime API connection. Write failures are ignored; the
	// journal remains the source of truth.
	TopicsProjectionPath string
	// AvatarNameSet is the name set new topics' avatars are named from (avatars.name_set), read as
	// each topic comes into being; nil, or a set it does not know, is the rare names.
	AvatarNameSet func() string
	// AvatarRoles is the role set the avatars are on (avatars.role_set), read as each new topic's
	// avatar is drawn; nil, or a nil result, means they are named from AvatarNameSet.
	AvatarRoles func() *taskdomain.AvatarRoleSet
}

type ConsoleFileStore struct {
	onTaskUpdate  func(previous, next TaskInfo, trigger TaskTrigger)
	avatarNameSet func() string
	avatarRoles   func() *taskdomain.AvatarRoleSet
	mu            sync.RWMutex

	rootDir              string
	target               string
	topicsProjectionPath string
	journalDir           string
	persist              bool
	skipRecovery         bool
	journal              *domainjournal.Journal
	// ownsJournal is set when the store opened the journal itself, from a directory. A journal
	// handed in through the options belongs to whoever opened it, and the store never closes it.
	ownsJournal         bool
	projectionCursor    domainjournal.Cursor
	savedSnapshotCursor domainjournal.Cursor
	hasSavedSnapshot    bool
	projectionErr       error

	items             map[string]TaskInfo
	topics            map[string]TopicInfo
	triggers          map[string]TaskTrigger
	orderedIDs        []string
	orderedIDsByTopic map[string][]string
	orderedTopicIDs   []string

	// incognito is the set of incognito topics (console_store_incognito.go); leftIncognito, the
	// ones a stopped process left.
	incognito     map[string]bool
	leftIncognito []string
}

type legacyConsoleTopicFile struct {
	Version   int         `json:"version"`
	UpdatedAt time.Time   `json:"updated_at"`
	Items     []TopicInfo `json:"items"`
}

type legacyConsoleTaskEvent struct {
	Type    string       `json:"type"`
	At      time.Time    `json:"at"`
	Channel string       `json:"channel"`
	Trigger *TaskTrigger `json:"trigger,omitempty"`
	Task    TaskInfo     `json:"task"`
}

func NewConsoleFileStore(opts ConsoleFileStoreOptions) (*ConsoleFileStore, error) {
	rootDir := strings.TrimSpace(opts.RootDir)
	if opts.Persist && rootDir == "" {
		return nil, fmt.Errorf("console task store root dir is required")
	}
	s := &ConsoleFileStore{
		rootDir:              filepath.Clean(rootDir),
		onTaskUpdate:         opts.OnTaskUpdate,
		avatarNameSet:        opts.AvatarNameSet,
		avatarRoles:          opts.AvatarRoles,
		target:               consoleStoreTarget(opts.Target),
		topicsProjectionPath: cleanOptionalPath(opts.TopicsProjectionPath),
		persist:              opts.Persist,
		skipRecovery:         opts.SkipRecovery,
		journal:              opts.Journal,
		items:                map[string]TaskInfo{},
		topics:               map[string]TopicInfo{},
		triggers:             map[string]TaskTrigger{},
		orderedIDsByTopic:    map[string][]string{},
	}
	journalDir := cleanOptionalPath(opts.JournalDir)
	if s.journal == nil && journalDir != "" {
		journal, err := taskdomain.NewJournal(journalDir)
		if err != nil {
			return nil, err
		}
		s.journal = journal
		s.ownsJournal = true
	}
	if s.persist && s.journal == nil {
		return nil, fmt.Errorf("journal dir is required")
	}
	if s.journal != nil {
		s.journalDir = journalDir
	}
	if err := s.load(opts.Context); err != nil {
		s.closeOwnedJournal()
		return nil, err
	}
	return s, nil
}

// Close releases the journal handle the store opened for itself; a journal handed in through
// ConsoleFileStoreOptions.Journal stays open for its owner. The journal's connection pool is
// shared per directory (see domainjournal), so this closes the pool only when no other holder is
// left. The store still reads after Close; a write that needs the journal fails. Closing twice is
// harmless.
func (s *ConsoleFileStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeOwnedJournal()
	return nil
}

// closeOwnedJournal closes the journal when the store opened it. The handle stays in place: a
// closed journal still reads.
func (s *ConsoleFileStore) closeOwnedJournal() {
	if s.ownsJournal && s.journal != nil {
		_ = s.journal.Close()
	}
}

func (s *ConsoleFileStore) ApplyConfig(opts ConsoleFileStoreOptions) error {
	if s == nil {
		return fmt.Errorf("console task store is nil")
	}
	rootDir := strings.TrimSpace(opts.RootDir)
	if opts.Persist && rootDir == "" {
		return fmt.Errorf("console task store root dir is required")
	}
	nextRootDir := filepath.Clean(rootDir)
	nextJournal := opts.Journal
	nextJournalDir := cleanOptionalPath(opts.JournalDir)
	ownsNext := false
	if nextJournal == nil && nextJournalDir != "" {
		var err error
		nextJournal, err = taskdomain.NewJournal(nextJournalDir)
		if err != nil {
			return err
		}
		ownsNext = true
	}
	// The store holds one journal handle of its own at a time: the one it opened here replaces the
	// one it opened before, which is closed once the new one is in place, and is closed itself
	// when the config is not applied.
	applied := false
	defer func() {
		if !applied && ownsNext {
			_ = nextJournal.Close()
		}
	}()
	if opts.Persist && nextJournal == nil {
		return fmt.Errorf("journal dir is required")
	}

	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()
	adopt := func() {
		if s.journal != nextJournal {
			s.closeOwnedJournal()
		}
		s.journal = nextJournal
		s.ownsJournal = ownsNext
		applied = true
	}

	sameJournal := sameConsoleJournalStorage(s.journal, s.journalDir, nextJournal, nextJournalDir)

	if !opts.Persist {
		s.rootDir = nextRootDir
		s.journalDir = nextJournalDir
		s.persist = false
		adopt()
		if !sameJournal {
			s.projectionCursor = domainjournal.Cursor{}
		}
		s.projectionErr = nil
		return nil
	}

	now := time.Now().UTC()
	nextCursor := s.projectionCursor
	if !sameJournal {
		var err error
		nextCursor, err = s.seedJournalLocked(nextJournal, now)
		if err != nil {
			return err
		}
	}
	projectionErr := s.saveSnapshotAtRootLocked(nextRootDir, now, nextCursor)
	s.rootDir = nextRootDir
	s.journalDir = nextJournalDir
	s.persist = true
	adopt()
	s.projectionCursor = nextCursor
	s.projectionErr = projectionErr
	return nil
}

// CreateTopic creates an empty topic with a seed title, which a generated title may replace.
func (s *ConsoleFileStore) CreateTopic(title string) (TopicInfo, error) {
	return s.createTopic(title, false)
}

// CreateNamedTopic creates an empty topic whose title, when given, is the user's own: generated
// titles leave it alone. Without a title the topic is named after its first task.
func (s *ConsoleFileStore) CreateNamedTopic(title string) (TopicInfo, error) {
	return s.createTopic(title, strings.TrimSpace(title) != "")
}

// CreateThreadTopic creates an empty work thread: a topic of the person's, named title (kept
// like a name the person gave), that the run of startedFrom (Solo or an ordinary topic) started.
func (s *ConsoleFileStore) CreateThreadTopic(title, startedFrom string) (TopicInfo, error) {
	return s.CreateThreadTopicWithRole(title, startedFrom, "")
}

// CreateThreadTopicWithRole is CreateThreadTopic for a thread whose avatar takes the role with
// roleID, when the avatars are on a role set (ConsoleFileStoreOptions.AvatarRoles). Without a role
// set the ID is not used; an ID the set does not have gives its first role.
func (s *ConsoleFileStore) CreateThreadTopicWithRole(title, startedFrom, roleID string) (TopicInfo, error) {
	return s.CreateThreadTopicWithModelProfile(title, startedFrom, roleID, "")
}

// CreateThreadTopicWithModelProfile is CreateThreadTopicWithRole with an assigned model profile
// stored with the thread's topic for every later task in it that names no profile of its own.
func (s *ConsoleFileStore) CreateThreadTopicWithModelProfile(title, startedFrom, roleID, modelProfile string) (TopicInfo, error) {
	startedFrom = strings.TrimSpace(startedFrom)
	if startedFrom == "" {
		return TopicInfo{}, BadRequest("invalid started_from topic")
	}
	return s.createTopicInfoWithRole(TopicInfo{
		Title:           strings.TrimSpace(title),
		TitleCustomized: strings.TrimSpace(title) != "",
		StartedFrom:     startedFrom,
		ModelProfile:    strings.TrimSpace(modelProfile),
	}, roleID)
}

// CreateCoderTopic creates a topic bound to a direct coding-CLI session (codex, claude, agy, grok).
// A roleID is the role chosen for the topic's avatar, as in CreateThreadTopicWithRole; the topic
// records that one was chosen (TopicCoder.RoleGiven).
func (s *ConsoleFileStore) CreateCoderTopic(title, startedFrom, roleID string, coder TopicCoder) (TopicInfo, error) {
	norm, err := taskdomain.NormalizeTopicCoder(&coder)
	if err != nil {
		return TopicInfo{}, BadRequest(err.Error())
	}
	norm.RoleGiven = strings.TrimSpace(roleID) != ""
	startedFrom = strings.TrimSpace(startedFrom)
	return s.createTopicInfoWithRole(TopicInfo{
		Title:           strings.TrimSpace(title),
		Icon:            "code",
		TitleCustomized: strings.TrimSpace(title) != "",
		StartedFrom:     startedFrom,
		Coder:           norm,
	}, roleID)
}

// ValidateThreadOrigin reports whether origin may start a work thread: Solo, the default topic,
// or an existing non-deleted ordinary topic that is not itself a work thread and not a reserved
// system topic (Awareness, TODO, Agent Link).
func (s *ConsoleFileStore) ValidateThreadOrigin(origin string) error {
	if s == nil {
		return fmt.Errorf("console task store is nil")
	}
	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()
	return s.validThreadOriginLocked(origin)
}

func (s *ConsoleFileStore) validThreadOriginLocked(origin string) error {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return BadRequest("invalid started_from topic")
	}
	if IsSoloTopicID(origin) {
		return nil
	}
	if origin == ConsoleDefaultTopicID {
		if topic, ok := s.topics[origin]; ok && (topicDeleted(topic) || strings.TrimSpace(topic.StartedFrom) != "") {
			return BadRequest("invalid started_from topic")
		}
		return nil
	}
	if IsReservedTopicID(origin) {
		return BadRequest("invalid started_from topic")
	}
	topic, ok := s.topics[origin]
	if !ok || topicDeleted(topic) {
		return BadRequest("invalid started_from topic")
	}
	if strings.TrimSpace(topic.StartedFrom) != "" {
		return BadRequest("a work thread cannot start another work thread")
	}
	return nil
}

// EnsureSoloTopic returns the Solo conversation, creating it on first use: one per agent, kept in
// the agent's own store. Calling it again changes nothing.
func (s *ConsoleFileStore) EnsureSoloTopic() (TopicInfo, error) {
	if s == nil {
		return TopicInfo{}, fmt.Errorf("console task store is nil")
	}
	now := time.Now().UTC()
	unlock, err := s.lockShared()
	if err != nil {
		return TopicInfo{}, err
	}
	defer unlock()
	if topic, ok := s.topics[ConsoleSoloTopicID]; ok && !topicDeleted(topic) {
		return topic, nil
	}
	topic := normalizeTopicInfo(TopicInfo{
		ID:        ConsoleSoloTopicID,
		Title:     ConsoleSoloTopicTitle,
		Avatar:    s.newTopicAvatarLocked(),
		CreatedAt: now,
		UpdatedAt: now,
	})
	cursor, err := s.appendTopicEventLocked(taskdomain.JournalTypeTopicUpsert, topic, now, TaskTrigger{})
	if err != nil {
		return TopicInfo{}, err
	}
	s.topics[topic.ID] = topic
	s.orderedTopicIDs = upsertOrderedTopicID(s.orderedTopicIDs, s.topics, topic.ID)
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	return topic, nil
}

// TopicCreateOptions configures explicit topic creation (including pre-allocated IDs for worktrees,
// explicit qualified role avatars independent of global avatars.role_set, direct coder bindings,
// assigned model profiles, and attached plugins).
type TopicCreateOptions struct {
	ID              string
	Title           string
	TitleCustomized bool
	StartedFrom     string
	ModelProfile    string
	Coder           *TopicCoder
	Plugins         []string
	RoleSetID       string
	Role            *taskdomain.AvatarRole
}

// CreateTopicWithOptions creates a topic with explicit metadata and avatar role assignment in one
// journal event.
func (s *ConsoleFileStore) CreateTopicWithOptions(opts TopicCreateOptions) (TopicInfo, error) {
	if s == nil {
		return TopicInfo{}, fmt.Errorf("console task store is nil")
	}
	now := time.Now().UTC()
	id := strings.TrimSpace(opts.ID)
	if id == "" {
		id = buildConsoleTopicID()
	} else if IsReservedTopicID(id) {
		return TopicInfo{}, BadRequest("reserved topic id")
	}
	topic := TopicInfo{
		ID:              id,
		Title:           strings.TrimSpace(opts.Title),
		TitleCustomized: opts.TitleCustomized,
		StartedFrom:     strings.TrimSpace(opts.StartedFrom),
		ModelProfile:    strings.TrimSpace(opts.ModelProfile),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if opts.Coder != nil {
		norm, err := taskdomain.NormalizeTopicCoder(opts.Coder)
		if err != nil {
			return TopicInfo{}, BadRequest(err.Error())
		}
		norm.RoleGiven = opts.Role != nil || norm.RoleGiven
		topic.Coder = norm
		topic.Icon = "code"
		topic.ModelProfile = ""
	}
	if len(opts.Plugins) > 0 {
		normalizedPlugins, err := taskdomain.NormalizeTopicPlugins(opts.Plugins)
		if err != nil {
			return TopicInfo{}, BadRequest(err.Error())
		}
		topic.Plugins = normalizedPlugins
	}

	unlock, err := s.lockShared()
	if err != nil {
		return TopicInfo{}, err
	}
	defer unlock()
	if existing, exists := s.topics[topic.ID]; exists && !topicDeleted(existing) {
		return TopicInfo{}, fmt.Errorf("topic %q already exists", topic.ID)
	}
	if topic.StartedFrom != "" {
		if err := s.validThreadOriginLocked(topic.StartedFrom); err != nil {
			return TopicInfo{}, err
		}
	}
	if opts.Role != nil {
		avatar := s.newExplicitRoleTopicAvatarLocked(opts.RoleSetID, *opts.Role)
		avatar.RoleGiven = true
		topic.Avatar = avatar
	} else {
		topic.Avatar = s.newTopicAvatarLocked()
	}
	cursor, err := s.appendTopicEventLocked(taskdomain.JournalTypeTopicUpsert, topic, now, TaskTrigger{})
	if err != nil {
		return TopicInfo{}, err
	}
	s.topics[topic.ID] = topic
	s.orderedTopicIDs = upsertOrderedTopicID(s.orderedTopicIDs, s.topics, topic.ID)
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	cp := topic
	cp.Coder = taskdomain.CloneTopicCoder(topic.Coder)
	return cp, nil
}

func (s *ConsoleFileStore) createTopic(title string, customized bool) (TopicInfo, error) {
	return s.createTopicInfo(TopicInfo{Title: strings.TrimSpace(title), TitleCustomized: customized})
}

func (s *ConsoleFileStore) createTopicInfo(topic TopicInfo) (TopicInfo, error) {
	return s.createTopicInfoWithRole(topic, "")
}

func (s *ConsoleFileStore) createTopicInfoWithRole(topic TopicInfo, roleID string) (TopicInfo, error) {
	if s == nil {
		return TopicInfo{}, fmt.Errorf("console task store is nil")
	}
	now := time.Now().UTC()
	topic.ID = buildConsoleTopicID()
	topic.CreatedAt = now
	topic.UpdatedAt = now

	unlock, err := s.lockShared()
	if err != nil {
		return TopicInfo{}, err
	}
	defer unlock()
	if strings.TrimSpace(topic.StartedFrom) != "" {
		if err := s.validThreadOriginLocked(topic.StartedFrom); err != nil {
			return TopicInfo{}, err
		}
	}
	topic.Avatar = s.newTopicAvatarWithRoleLocked(roleID)
	cursor, err := s.appendTopicEventLocked(taskdomain.JournalTypeTopicUpsert, topic, now, TaskTrigger{})
	if err != nil {
		return TopicInfo{}, err
	}
	s.topics[topic.ID] = topic
	s.orderedTopicIDs = upsertOrderedTopicID(s.orderedTopicIDs, s.topics, topic.ID)
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	return topic, nil
}

func (s *ConsoleFileStore) Upsert(info TaskInfo) error {
	return s.UpsertWithTrigger(info, TaskTrigger{}, "")
}

func (s *ConsoleFileStore) RecordTaskUpsert(info TaskInfo, trigger TaskTrigger) error {
	return s.UpsertWithTrigger(info, trigger, "")
}

func (s *ConsoleFileStore) UpsertWithTrigger(info TaskInfo, trigger TaskTrigger, topicTitle string) error {
	if s == nil {
		return nil
	}
	info = normalizeConsoleTaskInfo(info)
	if info.ID == "" {
		return nil
	}
	now := time.Now().UTC()

	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()

	info.TopicID = s.normalizeTopicIDLocked(info.TopicID)
	currentTopic, topicExists := s.topics[info.TopicID]
	revived := false
	if topicExists && topicDeleted(currentTopic) {
		if info.TopicID == ConsoleAwarenessTopicID {
			// The Awareness topic is the runtime's own: every heartbeat and poke records its task
			// there. A store that holds a deleted one (DeleteTopic used to accept it) gets it back
			// with the next run, in the same journal event as the task.
			currentTopic.DeletedAt = nil
			revived = true
		} else if _, exists := s.items[info.ID]; !exists {
			return fmt.Errorf("topic %q was deleted", info.TopicID)
		}
	}
	if _, exists := s.items[info.ID]; !exists && activeConsoleTask(info) && info.SteerTargetTaskID == "" {
		for _, other := range s.items {
			if other.TopicID == info.TopicID && activeConsoleTask(other) && other.SteerTargetTaskID == "" &&
				(trigger.Source == "chat" || s.triggers[other.ID].Source == "chat") {
				return ErrTopicBusy
			}
		}
	}
	effectiveTrigger := s.triggerForTaskLocked(info.ID, trigger)
	// A run a TODO item's schedule fired moves its topic up when it ends, and only when it came
	// to something (see UpdateWithTrigger); any other task moves its topic up as it is recorded.
	touch := !(topicExists && IsCronTopicID(info.TopicID) && isScheduledCronRunTrigger(effectiveTrigger))
	topic := nextConsoleTopic(currentTopic, topicExists, info.TopicID, topicTitle, now, touch)
	if !topicExists {
		// A topic a task brings into being (a job's, a channel's, an agent's): drawn now, and
		// recorded with the task.
		topic.Avatar = s.newTopicAvatarLocked()
		topic.Incognito = s.incognitoLocked(info.TopicID)
	}
	cursor, err := s.appendTaskEventLocked(info, &topic, now, effectiveTrigger, taskdomain.JournalTypeTaskUpsert)
	if err != nil {
		return err
	}
	previous, existed := s.items[info.ID]
	previousTopic := currentTopic
	s.items[info.ID] = info
	s.updateTaskOrderLocked(previous, existed, info)
	s.topics[topic.ID] = topic
	if !topicExists || revived || topicOrderChanged(previousTopic, topic) {
		s.orderedTopicIDs = upsertOrderedTopicID(s.orderedTopicIDs, s.topics, topic.ID)
	}
	if taskdomain.HasTaskTrigger(trigger) {
		s.triggers[info.ID] = taskdomain.NormalizeTaskTrigger(trigger)
	}
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	if s.onTaskUpdate != nil {
		s.onTaskUpdate(previous, info, s.triggers[info.ID])
	}
	return nil
}

// ReplaceTopicTasks replaces the person's message targetID with the new task info, the same
// topic's: the edited message and every task after it go, info comes in their place. It is one
// journal event (taskdomain.JournalTypeTaskReplace), so a reload sees either the old conversation
// or the edited one, never a part of each. Nothing changes when targetID is not in info's topic
// (ErrMessageNotFound), when the topic is gone (ErrTopicNotFound), or while any task of the topic
// is unfinished (ErrTopicRunning). It returns the dropped tasks' IDs, newest first.
func (s *ConsoleFileStore) ReplaceTopicTasks(targetID string, info TaskInfo, trigger TaskTrigger) ([]string, error) {
	if s == nil {
		return nil, fmt.Errorf("console task store is nil")
	}
	targetID = strings.TrimSpace(targetID)
	info = normalizeConsoleTaskInfo(info)
	if targetID == "" || info.ID == "" || targetID == info.ID {
		return nil, ErrMessageNotFound
	}
	now := time.Now().UTC()

	unlock, err := s.lockShared()
	if err != nil {
		return nil, err
	}
	defer unlock()

	info.TopicID = s.normalizeTopicIDLocked(info.TopicID)
	topic, ok := s.topics[info.TopicID]
	if !ok || topicDeleted(topic) {
		return nil, ErrTopicNotFound
	}
	target, ok := s.items[targetID]
	if !ok || strings.TrimSpace(target.TopicID) != info.TopicID {
		return nil, ErrMessageNotFound
	}
	if _, exists := s.items[info.ID]; exists {
		return nil, fmt.Errorf("task %q already exists", info.ID)
	}
	for _, id := range s.orderedIDsByTopic[info.TopicID] {
		if activeConsoleTask(s.items[id]) {
			return nil, ErrTopicRunning
		}
	}
	// The topic's tasks newest first: the edited message and everything newer go. Work thread
	// cards and summaries stay: the threads run on in their own topics whatever becomes of the
	// message that started them, and their cards are the way to them.
	removed := make([]string, 0, 4)
	for _, id := range s.orderedIDsByTopic[info.TopicID] {
		item := s.items[id]
		if id != targetID && !taskComesBefore(item, target) {
			continue
		}
		if soloRecordID(id) {
			continue
		}
		removed = append(removed, id)
	}
	effectiveTrigger := taskdomain.NormalizeTaskTrigger(trigger)
	topic = nextConsoleTopic(topic, true, info.TopicID, "", now, true)
	cursor, err := s.appendTaskReplaceLocked(now, effectiveTrigger, info, &topic, removed)
	if err != nil {
		return nil, err
	}
	s.applyTaskReplaceLocked(info, effectiveTrigger, removed)
	s.topics[topic.ID] = topic
	s.orderedTopicIDs = upsertOrderedTopicID(s.orderedTopicIDs, s.topics, topic.ID)
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	if s.onTaskUpdate != nil {
		s.onTaskUpdate(TaskInfo{}, info, s.triggers[info.ID])
	}
	return removed, nil
}

// ClearTopicTasks drops every finished task of keepID's topic but keepID itself: `/clear` in the
// Console, whose own task (keepID) stays as the one thing said since. Tasks still under way stay,
// and so do Solo's cards and summaries of its work threads, as in ReplaceTopicTasks. It is one
// journal event (taskdomain.JournalTypeTaskReplace, with keepID's task as it is), so a reload sees
// the whole conversation or none of it. It returns the dropped tasks' IDs, newest first.
func (s *ConsoleFileStore) ClearTopicTasks(keepID string) ([]string, error) {
	if s == nil {
		return nil, fmt.Errorf("console task store is nil")
	}
	keepID = strings.TrimSpace(keepID)
	now := time.Now().UTC()

	unlock, err := s.lockShared()
	if err != nil {
		return nil, err
	}
	defer unlock()

	keep, ok := s.items[keepID]
	if !ok {
		return nil, ErrMessageNotFound
	}
	topicID := strings.TrimSpace(keep.TopicID)
	topic, ok := s.topics[topicID]
	if !ok || topicDeleted(topic) {
		return nil, ErrTopicNotFound
	}
	removed := make([]string, 0, len(s.orderedIDsByTopic[topicID]))
	for _, id := range s.orderedIDsByTopic[topicID] {
		if id == keepID || activeConsoleTask(s.items[id]) {
			continue
		}
		if soloRecordID(id) {
			continue
		}
		removed = append(removed, id)
	}
	if len(removed) == 0 {
		return nil, nil
	}
	trigger := s.triggers[keepID]
	cursor, err := s.appendTaskReplaceLocked(now, trigger, keep, &topic, removed)
	if err != nil {
		return nil, err
	}
	s.applyTaskReplaceLocked(keep, trigger, removed)
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	return removed, nil
}

// applyTaskReplaceLocked drops the removed tasks and records info, for ReplaceTopicTasks and for
// the journal's task_replace events on replay.
func (s *ConsoleFileStore) applyTaskReplaceLocked(info TaskInfo, trigger TaskTrigger, removed []string) {
	for _, id := range removed {
		previous, ok := s.items[id]
		if !ok {
			continue
		}
		delete(s.items, id)
		delete(s.triggers, id)
		s.orderedIDs = removeOrderedTaskID(s.orderedIDs, id)
		topicID := strings.TrimSpace(previous.TopicID)
		if ids := removeOrderedTaskID(s.orderedIDsByTopic[topicID], id); len(ids) > 0 {
			s.orderedIDsByTopic[topicID] = ids
		} else {
			delete(s.orderedIDsByTopic, topicID)
		}
	}
	previous, existed := s.items[info.ID]
	s.items[info.ID] = info
	s.updateTaskOrderLocked(previous, existed, info)
	if taskdomain.HasTaskTrigger(trigger) {
		s.triggers[info.ID] = taskdomain.NormalizeTaskTrigger(trigger)
	}
}

func (s *ConsoleFileStore) Update(id string, fn func(*TaskInfo)) error {
	return s.UpdateWithTrigger(id, TaskTrigger{}, fn)
}

// SetUserReaction checks the originating message's conversation and persists its single
// agent reaction under the same lock. Repeating an emoji does not append another journal event.
func (s *ConsoleFileStore) SetUserReaction(id, topicID, conversationID, emoji string) error {
	if s == nil || id == "" || topicID == "" || conversationID == "" {
		return fmt.Errorf("message_react: originating target is required")
	}
	if strings.TrimSpace(emoji) == "" {
		return fmt.Errorf("message_react: emoji is required")
	}
	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()
	item, ok := s.items[id]
	if !ok {
		return fmt.Errorf("message_react: target %q not found", id)
	}
	if item.TopicID != topicID || item.Conversation == nil || item.Conversation.ConversationID != conversationID {
		return fmt.Errorf("message_react: unauthorized target conversation")
	}
	if item.Task == "" && len(item.FileReferences) == 0 {
		return fmt.Errorf("message_react: target has no originating user message")
	}
	if item.UserReaction == emoji {
		return nil
	}
	item.UserReaction = emoji
	cursor, err := s.appendTaskEventLocked(item, nil, time.Now().UTC(), s.triggerForTaskLocked(id, TaskTrigger{}), taskdomain.JournalTypeTaskUpdate)
	if err != nil {
		return err
	}
	s.items[id] = item
	s.projectionCursor = cursor
	return nil
}

func (s *ConsoleFileStore) RecordTaskUpdate(id string, trigger TaskTrigger, fn func(*TaskInfo)) error {
	return s.UpdateWithTrigger(id, trigger, fn)
}

func (s *ConsoleFileStore) UpdateWithTrigger(id string, trigger TaskTrigger, fn func(*TaskInfo)) error {
	if s == nil || fn == nil {
		return nil
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	now := time.Now().UTC()

	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()

	item, ok := s.items[id]
	if !ok {
		return nil
	}
	fn(&item)
	item = normalizeConsoleTaskInfo(item)
	item.ID = id
	item.TopicID = s.normalizeTopicIDLocked(item.TopicID)
	previous := s.items[id]
	effectiveTrigger := s.triggerForTaskLocked(id, trigger)
	// A scheduled TODO run moves its topic up as it ends, unless it found nothing to do: a quiet
	// run leaves the topic where it was in the list.
	var touched *TopicInfo
	if activeConsoleTask(previous) && !activeConsoleTask(item) && !IsQuietTask(item) &&
		IsCronTopicID(item.TopicID) && isScheduledCronRunTrigger(effectiveTrigger) {
		if topic, ok := s.topics[item.TopicID]; ok && !topicDeleted(topic) {
			topic.UpdatedAt = now
			touched = &topic
		}
	}
	cursor, err := s.appendTaskEventLocked(item, touched, now, effectiveTrigger, taskdomain.JournalTypeTaskUpdate)
	if err != nil {
		return err
	}
	s.items[id] = item
	s.updateTaskOrderLocked(previous, true, item)
	if touched != nil {
		s.topics[touched.ID] = *touched
		s.orderedTopicIDs = upsertOrderedTopicID(s.orderedTopicIDs, s.topics, touched.ID)
	}
	if taskdomain.HasTaskTrigger(trigger) {
		s.triggers[id] = taskdomain.NormalizeTaskTrigger(trigger)
	}
	s.projectionCursor = cursor
	if touched != nil {
		s.persistTopicsProjectionLocked(now)
	}
	if s.onTaskUpdate != nil {
		s.onTaskUpdate(previous, item, s.triggers[id])
	}
	return nil
}

// ProjectionError reports the latest startup snapshot write or load failure.
// Task and topic events remain committed in the journal and replay from the
// saved cursor.
func (s *ConsoleFileStore) ProjectionError() error {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.projectionErr
}

func (s *ConsoleFileStore) Get(id string) (*TaskInfo, bool) {
	if s == nil {
		return nil, false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, false
	}
	unlock, err := s.lockShared()
	if err != nil {
		return nil, false
	}
	defer unlock()
	item, ok := s.items[id]
	if !ok {
		return nil, false
	}
	cp := item
	return &cp, true
}

// TopicIsWorkThread reports whether the stored topic id is a work thread started from another
// topic (Solo or an ordinary topic).
func (s *ConsoleFileStore) TopicIsWorkThread(id string) bool {
	topic, ok := s.GetTopic(id)
	return ok && strings.TrimSpace(topic.StartedFrom) != ""
}

// TopicStartedFromSolo reports whether the stored topic id is a work thread Solo started.
func (s *ConsoleFileStore) TopicStartedFromSolo(id string) bool {
	topic, ok := s.GetTopic(id)
	return ok && IsSoloTopicID(topic.StartedFrom)
}

func (s *ConsoleFileStore) GetTopic(id string) (*TopicInfo, bool) {
	if s == nil {
		return nil, false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, false
	}
	unlock, err := s.lockShared()
	if err != nil {
		return nil, false
	}
	defer unlock()
	topic, ok := s.topics[id]
	if !ok {
		return nil, false
	}
	cp := topic
	cp.Coder = taskdomain.CloneTopicCoder(topic.Coder)
	return &cp, true
}

func (s *ConsoleFileStore) GetTrigger(taskID string) (TaskTrigger, bool) {
	if s == nil {
		return TaskTrigger{}, false
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return TaskTrigger{}, false
	}
	unlock, err := s.lockShared()
	if err != nil {
		return TaskTrigger{}, false
	}
	defer unlock()
	trigger, ok := s.triggers[taskID]
	if !ok {
		return TaskTrigger{}, false
	}
	return trigger, true
}

func (s *ConsoleFileStore) List(opts TaskListOptions) []TaskInfo {
	if s == nil {
		return nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = taskListDefaultLimit
	}
	if limit > taskListInternalMaxLimit {
		limit = taskListInternalMaxLimit
	}
	statusNorm := strings.TrimSpace(strings.ToLower(string(opts.Status)))
	topicID := strings.TrimSpace(opts.TopicID)

	cursor, cursorOK := pagination.ParseKeysetCursor(opts.Cursor)
	useCursor := cursorOK && strings.TrimSpace(opts.Cursor) != ""
	unlock, err := s.lockShared()
	if err != nil {
		return nil
	}
	defer unlock()
	orderedIDs := s.orderedIDs
	if topicID != "" {
		orderedIDs = s.orderedIDsByTopic[topicID]
	}
	start := 0
	if useCursor {
		start = sort.Search(len(orderedIDs), func(i int) bool {
			item := s.items[orderedIDs[i]]
			return pagination.FollowsKeysetCursor(item.CreatedAt, item.ID, cursor)
		})
	}
	out := make([]TaskInfo, 0, limit)
	for _, id := range orderedIDs[start:] {
		item, ok := s.items[id]
		if !ok {
			continue
		}
		if statusNorm != "" && strings.ToLower(string(item.Status)) != statusNorm {
			continue
		}
		if topicID != "" && strings.TrimSpace(item.TopicID) != topicID {
			continue
		}
		if topicID == "" && !opts.AllTopics && (strings.TrimSpace(item.TopicID) == ConsoleAwarenessTopicID || IsAgentLinkTopicID(item.TopicID) || IsCronTopicID(item.TopicID)) {
			continue
		}
		if topicDeleted(s.topics[strings.TrimSpace(item.TopicID)]) {
			continue
		}
		// A list across topics is not the incognito topic's own view.
		if topicID == "" && s.incognitoLocked(item.TopicID) {
			continue
		}
		out = append(out, item)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// ActiveTasks returns every task currently in queued, running, or pending status across all topics
// (including incognito/stealth, awareness, cron, and Agent Link topics) without pagination caps.
func (s *ConsoleFileStore) ActiveTasks() ([]TaskInfo, error) {
	if s == nil {
		return nil, nil
	}
	unlock, err := s.lockShared()
	if err != nil {
		return nil, err
	}
	defer unlock()
	var out []TaskInfo
	for _, item := range s.items {
		switch item.Status {
		case TaskQueued, TaskRunning, TaskPending:
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *ConsoleFileStore) updateTaskOrderLocked(previous TaskInfo, existed bool, next TaskInfo) {
	orderChanged := !existed || taskOrderChanged(previous, next)
	previousTopicID := strings.TrimSpace(previous.TopicID)
	nextTopicID := strings.TrimSpace(next.TopicID)
	topicChanged := existed && previousTopicID != nextTopicID
	if orderChanged {
		s.orderedIDs = upsertOrderedTaskID(s.orderedIDs, s.items, next.ID)
	}
	if s.orderedIDsByTopic == nil {
		s.orderedIDsByTopic = map[string][]string{}
	}
	if topicChanged {
		previousIDs := removeOrderedTaskID(s.orderedIDsByTopic[previousTopicID], next.ID)
		if len(previousIDs) == 0 {
			delete(s.orderedIDsByTopic, previousTopicID)
		} else {
			s.orderedIDsByTopic[previousTopicID] = previousIDs
		}
	}
	if orderChanged || topicChanged {
		s.orderedIDsByTopic[nextTopicID] = upsertOrderedTaskID(s.orderedIDsByTopic[nextTopicID], s.items, next.ID)
	}
}

func (s *ConsoleFileStore) ListTopicsPage(opts TopicListOptions) []TopicInfo {
	if s == nil {
		return nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = topicListDefaultLimit
	}
	if limit > topicListInternalMax {
		limit = topicListInternalMax
	}
	cursor, cursorOK := pagination.ParseKeysetCursor(opts.Cursor)
	useCursor := cursorOK && strings.TrimSpace(opts.Cursor) != ""
	unlock, err := s.lockShared()
	if err != nil {
		return nil
	}
	defer unlock()
	start := 0
	if useCursor {
		start = sort.Search(len(s.orderedTopicIDs), func(i int) bool {
			topic := s.topics[s.orderedTopicIDs[i]]
			return pagination.FollowsKeysetCursor(topic.UpdatedAt, topic.ID, cursor)
		})
	}
	out := make([]TopicInfo, 0, limit)
	for _, id := range s.orderedTopicIDs[start:] {
		topic, ok := s.topics[id]
		if !ok || topicDeleted(topic) || (!opts.IncludeIncognito && s.incognitoLocked(id)) {
			continue
		}
		topic.Coder = taskdomain.CloneTopicCoder(topic.Coder)
		out = append(out, topic)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (s *ConsoleFileStore) DeleteTopic(id string) (bool, error) {
	if s == nil {
		return false, fmt.Errorf("console task store is nil")
	}
	id = strings.TrimSpace(id)
	// An Agent Link agent's topic stays: its next message would land in a deleted topic. So does a
	// TODO item's topic, for its next run, Solo, the owner's one conversation, and Awareness, where
	// every heartbeat and poke records its run.
	if id == "" || IsReservedTopicID(id) {
		return false, nil
	}
	now := time.Now().UTC()

	unlock, err := s.lockShared()
	if err != nil {
		return false, err
	}
	defer unlock()

	topic, ok := s.topics[id]
	if !ok {
		return false, nil
	}
	if topic.DeletedAt != nil {
		return true, nil
	}
	// Leaving an incognito topic: it and its history go, whatever still runs in it (the caller
	// stops that), and nothing is recorded.
	if s.incognitoLocked(id) {
		s.purgeIncognitoTopicLocked(id)
		return true, nil
	}
	for _, task := range s.items {
		if task.TopicID == id && activeConsoleTask(task) && (s.skipRecovery || s.triggers[task.ID].Source == "chat") {
			return false, ErrTopicBusy
		}
	}
	topic.DeletedAt = &now
	topic.UpdatedAt = now
	cursor, err := s.appendTopicEventLocked(taskdomain.JournalTypeTopicDeleted, topic, now, TaskTrigger{})
	if err != nil {
		return false, err
	}
	s.topics[id] = topic
	s.orderedTopicIDs = removeOrderedTopicID(s.orderedTopicIDs, id)
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	return true, nil
}

func (s *ConsoleFileStore) SetTopicTitle(id string, title string) error {
	return s.setTopicTitle(id, title, "", "", false)
}

func (s *ConsoleFileStore) SetTopicTitleFromLLM(id, expectedTitle, title, icon string) error {
	return s.setTopicTitle(id, title, icon, expectedTitle, true)
}

func (s *ConsoleFileStore) setTopicTitle(id, title, icon, expectedTitle string, fromLLM bool) error {
	if s == nil {
		return fmt.Errorf("console task store is nil")
	}
	id = strings.TrimSpace(id)
	title = strings.TrimSpace(title)
	if id == "" {
		return fmt.Errorf("missing topic id")
	}
	if title == "" {
		return fmt.Errorf("missing topic title")
	}
	now := time.Now().UTC()

	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()

	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) {
		return fmt.Errorf("topic %q not found", id)
	}
	if fromLLM && (topic.LLMTitleGeneratedAt != nil || topic.TitleCustomized || topic.TitleRevision != 0 || topic.Title != expectedTitle) {
		return nil
	}
	topic.Title = title
	if fromLLM {
		topic.LLMTitleGeneratedAt = &now
		topic.Icon = taskdomain.NormalizeTopicIcon(icon)
	} else {
		topic.TitleCustomized = true
	}
	topic.UpdatedAt = now
	topic.TitleRevision++
	return s.saveTopicTitleLocked(topic, now)
}

// TopicTitleMaxRunes bounds a topic title a person types; generated titles keep to it too.
const TopicTitleMaxRunes = 72

// RenameTopic sets the title a person chose for one of their topics. The title is trimmed and its
// runs of white space (line breaks included) become single spaces. It counts as customized and
// moves the title revision on, so the first-message naming and any regeneration started before it
// leave it alone. The icon stays. Reserved topics keep their own titles: a TODO item's follows the
// item.
func (s *ConsoleFileStore) RenameTopic(id, title string) (TopicInfo, error) {
	if s == nil {
		return TopicInfo{}, fmt.Errorf("console task store is nil")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return TopicInfo{}, BadRequest("missing topic id")
	}
	if IsReservedTopicID(id) {
		return TopicInfo{}, BadRequest("topic cannot be renamed")
	}
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return TopicInfo{}, BadRequest("missing topic title")
	}
	if utf8.RuneCountInString(title) > TopicTitleMaxRunes {
		return TopicInfo{}, BadRequest(fmt.Sprintf("topic title is longer than %d characters", TopicTitleMaxRunes))
	}
	unlock, err := s.lockShared()
	if err != nil {
		return TopicInfo{}, err
	}
	defer unlock()
	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) {
		return TopicInfo{}, ErrTopicNotFound
	}
	now := time.Now().UTC()
	topic.Title = title
	topic.TitleCustomized = true
	topic.TitleRevision++
	topic.UpdatedAt = now
	if err := s.saveTopicTitleLocked(topic, now); err != nil {
		return TopicInfo{}, err
	}
	return s.topics[id], nil
}

// SetCronTopicTitle renames the topic of the TODO item with this ID after the item, so a saved
// item's topic follows its title at once, not only at its next run. An item without a topic gets
// none, and the topic keeps its place in the list, which the latest run orders.
func (s *ConsoleFileStore) SetCronTopicTitle(taskID, title string) error {
	if s == nil {
		return fmt.Errorf("console task store is nil")
	}
	id := CronTopicID(taskID)
	title = strings.TrimSpace(title)
	if !IsCronTopicID(id) || title == "" {
		return nil
	}
	now := time.Now().UTC()

	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()

	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) || topic.Title == title {
		return nil
	}
	topic.Title = title
	topic.TitleCustomized = true
	topic.TitleRevision++
	return s.saveTopicTitleLocked(topic, now)
}

// SetCronTopicIconFromLLM sets the icon generated for a TODO item's topic at its first run. The
// title stays the item's and the topic keeps its place in the list. A topic that has a generated
// icon by now keeps it.
func (s *ConsoleFileStore) SetCronTopicIconFromLLM(id, icon string) error {
	if s == nil {
		return fmt.Errorf("console task store is nil")
	}
	id = strings.TrimSpace(id)
	if !IsCronTopicID(id) {
		return nil
	}
	now := time.Now().UTC()

	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()

	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) || topic.LLMTitleGeneratedAt != nil {
		return nil
	}
	topic.Icon = taskdomain.NormalizeTopicIcon(icon)
	topic.LLMTitleGeneratedAt = &now
	topic.TitleRevision++
	return s.saveTopicTitleLocked(topic, now)
}

// SetCronTopicRunModel records the provider and model a TODO item's run uses. The topic keeps its
// place in the list and its naming.
func (s *ConsoleFileStore) SetCronTopicRunModel(id, provider, model string) error {
	if s == nil {
		return fmt.Errorf("console task store is nil")
	}
	id = strings.TrimSpace(id)
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	if !IsCronTopicID(id) {
		return nil
	}
	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()

	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) || (topic.LLMProvider == provider && topic.LLMModel == model) {
		return nil
	}
	topic.LLMProvider = provider
	topic.LLMModel = model
	return s.saveTopicTitleLocked(topic, time.Now().UTC())
}

// BeginTopicTitleRegeneration invalidates pending naming results without changing
// the displayed title, icon or topic ordering. Its revision survives a restart.
func (s *ConsoleFileStore) BeginTopicTitleRegeneration(id string) (TopicInfo, error) {
	unlock, err := s.lockShared()
	if err != nil {
		return TopicInfo{}, err
	}
	defer unlock()
	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) {
		return TopicInfo{}, ErrTopicTitleChanged
	}
	topic.TitleRevision++
	if err := s.saveTopicTitleLocked(topic, time.Now().UTC()); err != nil {
		return TopicInfo{}, err
	}
	return topic, nil
}

// CompleteTopicTitleRegeneration applies a regenerated title and icon. A TODO item's topic takes
// the icon alone: its title is the item's, and the latest run orders it in the list.
func (s *ConsoleFileStore) CompleteTopicTitleRegeneration(id string, revision uint64, title, icon string) (TopicInfo, error) {
	unlock, err := s.lockShared()
	if err != nil {
		return TopicInfo{}, err
	}
	defer unlock()
	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) || revision == 0 || topic.TitleRevision != revision {
		return TopicInfo{}, ErrTopicTitleChanged
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return TopicInfo{}, fmt.Errorf("missing topic title")
	}
	now := time.Now().UTC()
	if !IsCronTopicID(id) {
		topic.Title = title
		topic.TitleCustomized = false
		topic.UpdatedAt = now
	}
	topic.Icon = taskdomain.NormalizeTopicIcon(icon)
	topic.TitleRevision++
	topic.LLMTitleGeneratedAt = &now
	if err := s.saveTopicTitleLocked(topic, now); err != nil {
		return TopicInfo{}, err
	}
	return topic, nil
}

// SetTopicTags replaces a topic's tags. It leaves updated_at alone, so tagging does not move the
// topic in the date-ordered list.
func (s *ConsoleFileStore) SetTopicTags(id string, tags []string) (TopicInfo, error) {
	if s == nil {
		return TopicInfo{}, fmt.Errorf("console task store is nil")
	}
	id = strings.TrimSpace(id)
	normalized, err := taskdomain.NormalizeTopicTags(tags)
	if err != nil {
		return TopicInfo{}, BadRequest(err.Error())
	}
	unlock, err := s.lockShared()
	if err != nil {
		return TopicInfo{}, err
	}
	defer unlock()
	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) {
		return TopicInfo{}, ErrTopicNotFound
	}
	topic.Tags = normalized
	now := time.Now().UTC()
	cursor, err := s.appendTopicEventLocked(taskdomain.JournalTypeTopicTagsUpdated, topic, now, TaskTrigger{})
	if err != nil {
		return TopicInfo{}, err
	}
	s.topics[id] = topic
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	return topic, nil
}

// SetTopicPlugins replaces the plugins loaded in a topic. Like tagging, it leaves updated_at
// alone.
func (s *ConsoleFileStore) SetTopicPlugins(id string, plugins []string) (TopicInfo, error) {
	if s == nil {
		return TopicInfo{}, fmt.Errorf("console task store is nil")
	}
	id = strings.TrimSpace(id)
	normalized, err := taskdomain.NormalizeTopicPlugins(plugins)
	if err != nil {
		return TopicInfo{}, BadRequest(err.Error())
	}
	unlock, err := s.lockShared()
	if err != nil {
		return TopicInfo{}, err
	}
	defer unlock()
	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) {
		return TopicInfo{}, ErrTopicNotFound
	}
	// An empty list, not none: the topic's plugins were set, to nothing.
	if normalized == nil {
		normalized = []string{}
	}
	topic.Plugins = normalized
	now := time.Now().UTC()
	cursor, err := s.appendTopicEventLocked(taskdomain.JournalTypeTopicPluginsUpdated, topic, now, TaskTrigger{})
	if err != nil {
		return TopicInfo{}, err
	}
	s.topics[id] = topic
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	return topic, nil
}

// UpdateTopicCoder mutates the direct-coder metadata of an existing coder topic and records
// a topic_coder_updated journal event without altering updated_at ordering.
func (s *ConsoleFileStore) UpdateTopicCoder(id string, fn func(*TopicCoder) error) (TopicInfo, error) {
	if s == nil {
		return TopicInfo{}, fmt.Errorf("console task store is nil")
	}
	if fn == nil {
		return TopicInfo{}, fmt.Errorf("coder update callback is required")
	}
	id = strings.TrimSpace(id)
	if id == "" || IsReservedTopicID(id) {
		return TopicInfo{}, BadRequest("topic does not support direct coder settings")
	}
	unlock, err := s.lockShared()
	if err != nil {
		return TopicInfo{}, err
	}
	defer unlock()
	topic, ok := s.topics[id]
	if !ok || topicDeleted(topic) {
		return TopicInfo{}, ErrTopicNotFound
	}
	if topic.Coder == nil {
		return TopicInfo{}, BadRequest("topic is not a direct coder topic")
	}
	nextCoder := *topic.Coder
	if err := fn(&nextCoder); err != nil {
		return TopicInfo{}, err
	}
	norm, err := taskdomain.NormalizeTopicCoder(&nextCoder)
	if err != nil {
		return TopicInfo{}, BadRequest(err.Error())
	}
	if *norm == *topic.Coder {
		cp := topic
		cp.Coder = taskdomain.CloneTopicCoder(topic.Coder)
		return cp, nil
	}
	topic.Coder = norm
	if !s.incognitoLocked(id) {
		now := time.Now().UTC()
		cursor, err := s.appendTopicEventLocked(taskdomain.JournalTypeTopicCoderUpdated, topic, now, TaskTrigger{})
		if err != nil {
			return TopicInfo{}, err
		}
		s.projectionCursor = cursor
		s.topics[id] = topic
		s.persistTopicsProjectionLocked(now)
	} else {
		s.topics[id] = topic
	}
	cp := topic
	cp.Coder = taskdomain.CloneTopicCoder(topic.Coder)
	return cp, nil
}

func (s *ConsoleFileStore) saveTopicTitleLocked(topic TopicInfo, now time.Time) error {
	topic = normalizeTopicInfo(topic)
	cursor, err := s.appendTopicEventLocked(taskdomain.JournalTypeTopicTitleUpdated, topic, now, TaskTrigger{})
	if err != nil {
		return err
	}
	previous := s.topics[topic.ID]
	s.topics[topic.ID] = topic
	if topicOrderChanged(previous, topic) {
		s.orderedTopicIDs = upsertOrderedTopicID(s.orderedTopicIDs, s.topics, topic.ID)
	}
	s.projectionCursor = cursor
	s.persistTopicsProjectionLocked(now)
	return nil
}

// TopicTitleTasks returns the first user task and a bounded recent history in
// chronological order. Slash commands are not conversation subjects.
func (s *ConsoleFileStore) TopicTitleTasks(id string, recentLimit int) []TaskInfo {
	unlock, err := s.lockShared()
	if err != nil {
		return nil
	}
	defer unlock()
	if topic, ok := s.topics[id]; !ok || topicDeleted(topic) || recentLimit <= 0 {
		return nil
	}
	var first TaskInfo
	recent := make([]TaskInfo, 0, recentLimit+1)
	for _, taskID := range s.orderedIDsByTopic[id] {
		task := s.items[taskID]
		text := strings.TrimSpace(task.Task)
		if text == "" || strings.HasPrefix(text, "/") {
			continue
		}
		first = task
		if len(recent) < recentLimit {
			recent = append(recent, task)
		}
	}
	if len(recent) > 0 && recent[len(recent)-1].ID != first.ID {
		recent = append(recent, first)
	}
	for i, j := 0, len(recent)-1; i < j; i, j = i+1, j-1 {
		recent[i], recent[j] = recent[j], recent[i]
	}
	return recent
}

func (s *ConsoleFileStore) load(ctx context.Context) error {
	unlock, err := s.lockState()
	if err != nil {
		return err
	}
	defer unlock()

	if !s.persist {
		return nil
	}
	s.loadLeftIncognitoTopicIDsLocked()

	snapSpan := startupprofile.StartContext(ctx, "task_store.load_snapshot")
	start, loadedSnapshot, err := s.loadSnapshotLocked()
	snapSpan.End(startupprofile.KV("ok", err == nil), startupprofile.KV("tasks", len(s.items)), startupprofile.KV("topics", len(s.topics)))
	if err != nil {
		s.items = map[string]TaskInfo{}
		s.topics = map[string]TopicInfo{}
		s.triggers = map[string]TaskTrigger{}
		s.projectionCursor = domainjournal.Cursor{}
		s.projectionErr = err
		start = domainjournal.Cursor{}
		loadedSnapshot = false
	}
	replaySpan := startupprofile.StartContext(ctx, "task_store.replay_journal")
	err = s.replayJournalLocked(start)
	replaySpan.End(startupprofile.KV("ok", err == nil), startupprofile.KV("tasks", len(s.items)))
	if err != nil {
		return err
	}
	moved := s.moveAgentLinkTasksLocked()
	pruned := s.pruneUnusedDefaultTopicLocked()
	now := time.Now().UTC()
	recovered := false
	if !s.skipRecovery {
		var recErr error
		recovered, recErr = s.recoverNonTerminalTasksLocked(now, false)
		if recErr != nil {
			return recErr
		}
	}
	s.orderedIDs = rebuildOrderedTaskIDs(s.items)
	s.orderedIDsByTopic = groupOrderedTaskIDsByTopic(s.orderedIDs, s.items)
	s.orderedTopicIDs = rebuildOrderedTopicIDs(s.topics)

	snapshotDirty := !loadedSnapshot || s.projectionCursor != start || moved || pruned || recovered
	topicsDirty := snapshotDirty
	if !topicsDirty && s.topicsProjectionPath != "" {
		if _, statErr := os.Stat(s.topicsProjectionPath); statErr != nil {
			topicsDirty = true
		}
	}
	persistSpan := startupprofile.StartContext(ctx, "task_store.persist_projections")
	if snapshotDirty {
		s.projectionErr = s.persistSnapshotLocked(now)
	}
	if topicsDirty {
		s.persistTopicsProjectionLocked(now)
	}
	persistSpan.End(
		startupprofile.KV("tasks", len(s.items)),
		startupprofile.KV("topics", len(s.topics)),
		startupprofile.KV("snapshot_written", snapshotDirty),
		startupprofile.KV("topics_written", topicsDirty),
	)
	return nil
}

// persistTopicsProjectionLocked mirrors the current topic list into the
// optional projection file. Best effort: the file is a read cache for local
// clients and the journal stays authoritative.
func (s *ConsoleFileStore) persistTopicsProjectionLocked(now time.Time) {
	if s.topicsProjectionPath == "" {
		return
	}
	items := make([]TopicInfo, 0, len(s.orderedTopicIDs))
	for _, id := range s.orderedTopicIDs {
		topic, ok := s.topics[id]
		if !ok || topicDeleted(topic) || s.incognitoLocked(id) {
			continue
		}
		items = append(items, normalizeTopicInfo(topic))
	}
	_ = topicproj.Save(s.topicsProjectionPath, items)
}

func (s *ConsoleFileStore) loadSnapshotLocked() (domainjournal.Cursor, bool, error) {
	snap, ok, err := loadTaskProjectionSnapshot(s.rootDir)
	if err != nil {
		return domainjournal.Cursor{}, false, err
	}
	if !ok {
		if err := s.loadLegacyProjectionLocked(); err != nil {
			return domainjournal.Cursor{}, false, err
		}
		return domainjournal.Cursor{}, false, nil
	}
	s.items = map[string]TaskInfo{}
	for _, item := range snap.Items {
		item = normalizeConsoleTaskInfo(item)
		if item.ID != "" {
			s.items[item.ID] = item
		}
	}
	s.topics = map[string]TopicInfo{}
	for _, topic := range snap.Topics {
		topic = normalizeTopicInfo(topic)
		if topic.ID != "" {
			s.topics[topic.ID] = topic
		}
	}
	s.triggers = map[string]TaskTrigger{}
	for id, trigger := range snap.Triggers {
		id = strings.TrimSpace(id)
		if id != "" && taskdomain.HasTaskTrigger(trigger) {
			s.triggers[id] = taskdomain.NormalizeTaskTrigger(trigger)
		}
	}
	s.projectionCursor = snap.Cursor
	s.savedSnapshotCursor = snap.Cursor
	s.hasSavedSnapshot = true
	return snap.Cursor, true, nil
}

func (s *ConsoleFileStore) loadLegacyProjectionLocked() error {
	if err := s.loadLegacyTopicsLocked(); err != nil {
		return err
	}
	return s.loadLegacyTaskLogsLocked()
}

func (s *ConsoleFileStore) loadLegacyTopicsLocked() error {
	path := filepath.Join(s.rootDir, "topic.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var file legacyConsoleTopicFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("parse legacy topic.json: %w", err)
	}
	if file.Version != 0 && file.Version != legacyConsoleTopicFileVersion {
		return fmt.Errorf("unsupported legacy topic.json version: %d", file.Version)
	}
	for _, item := range file.Items {
		topic := normalizeLegacyConsoleTopicInfo(item)
		if topic.ID != "" {
			s.topics[topic.ID] = topic
		}
	}
	return nil
}

func (s *ConsoleFileStore) loadLegacyTaskLogsLocked() error {
	logDir := filepath.Join(s.rootDir, legacyConsoleTaskLogDirName)
	entries, err := os.ReadDir(logDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(entry.Name()), ".jsonl") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		if err := s.loadLegacyTaskLogFileLocked(filepath.Join(logDir, name)); err != nil {
			return err
		}
	}
	return nil
}

func (s *ConsoleFileStore) loadLegacyTaskLogFileLocked(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event legacyConsoleTaskEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return fmt.Errorf("parse legacy task log %s line %d: %w", filepath.Base(path), lineNo, err)
		}
		if event.Type != taskdomain.JournalTypeTaskUpsert {
			continue
		}
		info := normalizeLegacyConsoleTaskInfo(event.Task)
		if info.ID == "" {
			continue
		}
		info.TopicID = s.normalizeTopicIDLocked(info.TopicID)
		s.items[info.ID] = info
		if event.Trigger != nil && taskdomain.HasTaskTrigger(*event.Trigger) {
			s.triggers[info.ID] = taskdomain.NormalizeTaskTrigger(*event.Trigger)
		}
		s.ensureTopicLocked(info.TopicID, "", info.CreatedAt, false)
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read legacy task log %s: %w", filepath.Base(path), err)
	}
	return nil
}

func (s *ConsoleFileStore) replayJournalLocked(cursor domainjournal.Cursor) error {
	if s.journal == nil {
		return nil
	}
	return s.journal.ReplayFrom(cursor, func(rec domainjournal.Record) error {
		if rec.Event.Domain != taskdomain.JournalDomain {
			s.projectionCursor = rec.Cursor
			return nil
		}
		payload, err := taskdomain.DecodeJournalPayload(rec.Event.Payload)
		if err != nil {
			return fmt.Errorf("decode console task journal payload at seq %d: %w", rec.Ref.Seq, err)
		}
		s.projectionCursor = rec.Cursor
		if strings.TrimSpace(payload.Target) != "" && !strings.EqualFold(strings.TrimSpace(payload.Target), s.target) {
			return nil
		}
		switch rec.Event.Type {
		case taskdomain.JournalTypeTopicUpsert, taskdomain.JournalTypeTopicTitleUpdated, taskdomain.JournalTypeTopicTagsUpdated, taskdomain.JournalTypeTopicPluginsUpdated, taskdomain.JournalTypeTopicCoderUpdated, taskdomain.JournalTypeTopicDeleted:
			if payload.Topic == nil {
				return nil
			}
			topic := normalizeTopicInfo(*payload.Topic)
			if topic.ID != "" {
				s.topics[topic.ID] = topic
			}
		case taskdomain.JournalTypeTaskUpsert, taskdomain.JournalTypeTaskUpdate, taskdomain.JournalTypeTaskReplace:
			if payload.Task == nil {
				return nil
			}
			info := normalizeConsoleTaskInfo(*payload.Task)
			if info.ID == "" {
				return nil
			}
			// An edited message: the tasks it replaced go first (ReplaceTopicTasks). The caller
			// rebuilds the order once the replay is done.
			for _, id := range payload.RemovedTaskIDs {
				delete(s.items, strings.TrimSpace(id))
				delete(s.triggers, strings.TrimSpace(id))
			}
			s.items[info.ID] = info
			if payload.Trigger != nil && taskdomain.HasTaskTrigger(*payload.Trigger) {
				s.triggers[info.ID] = taskdomain.NormalizeTaskTrigger(*payload.Trigger)
			}
			if payload.Topic != nil {
				topic := normalizeTopicInfo(*payload.Topic)
				if topic.ID != "" {
					s.topics[topic.ID] = topic
				}
			} else {
				s.ensureTopicLocked(info.TopicID, "", info.CreatedAt, false)
			}
		}
		return nil
	})
}

func (s *ConsoleFileStore) recoverNonTerminalTasksLocked(now time.Time, chatOnly bool) (bool, error) {
	recovered := false
	for id, item := range s.items {
		switch item.Status {
		case TaskQueued, TaskRunning, TaskPending:
		default:
			continue
		}
		if chatOnly && s.triggers[id].Source != "chat" {
			continue
		}
		if trigger := s.triggers[id]; trigger.Source == "chat" && trigger.Ref != "" {
			live, err := s.chatSessionAlive(trigger.Ref)
			if err != nil {
				return recovered, err
			}
			if live {
				continue
			}
		}
		item.Status = TaskCanceled
		item.Error = "runtime restarted"
		item.FinishedAt = &now
		item.PendingAt = nil
		item.ApprovalRequestID = ""
		item.Result = nil
		cursor, err := s.appendTaskEventLocked(item, nil, now, s.triggerForTaskLocked(id, TaskTrigger{}), taskdomain.JournalTypeTaskUpdate)
		if err != nil {
			return recovered, err
		}
		s.items[id] = item
		s.projectionCursor = cursor
		recovered = true
	}
	return recovered, nil
}

func (s *ConsoleFileStore) appendTaskEventLocked(info TaskInfo, topic *TopicInfo, now time.Time, trigger TaskTrigger, defaultType string) (domainjournal.Cursor, error) {
	if s.journal == nil {
		return domainjournal.Cursor{}, nil
	}
	// An incognito topic's tasks are not recorded: the cursor stays where it is.
	if s.incognitoLocked(info.TopicID) {
		return s.projectionCursor, nil
	}
	return taskdomain.AppendJournalEvent(s.journal, s.target, defaultType, now, trigger, &info, topic)
}

func (s *ConsoleFileStore) appendTaskReplaceLocked(now time.Time, trigger TaskTrigger, info TaskInfo, topic *TopicInfo, removed []string) (domainjournal.Cursor, error) {
	if s.journal != nil && s.incognitoLocked(info.TopicID) {
		return s.projectionCursor, nil
	}
	return taskdomain.AppendTaskReplaceEvent(s.journal, s.target, now, trigger, info, topic, removed)
}

func (s *ConsoleFileStore) appendTopicEventLocked(typ string, topic TopicInfo, now time.Time, trigger TaskTrigger) (domainjournal.Cursor, error) {
	if s.journal == nil {
		return domainjournal.Cursor{}, nil
	}
	if s.incognitoLocked(topic.ID) {
		return s.projectionCursor, nil
	}
	topic = normalizeTopicInfo(topic)
	return taskdomain.AppendJournalEvent(s.journal, s.target, typ, now, trigger, nil, &topic)
}

func (s *ConsoleFileStore) persistSnapshotLocked(now time.Time) error {
	return s.persistSnapshotAtRootLocked(s.rootDir, now)
}

func (s *ConsoleFileStore) persistSnapshotAtRootLocked(rootDir string, now time.Time) error {
	if !s.persist {
		return nil
	}
	return s.saveSnapshotAtRootLocked(rootDir, now, s.projectionCursor)
}

func (s *ConsoleFileStore) saveSnapshotAtRootLocked(rootDir string, now time.Time, cursor domainjournal.Cursor) error {
	// Incognito topics and their tasks are in no snapshot.
	items := make([]TaskInfo, 0, len(s.items))
	for _, item := range s.items {
		if s.incognitoLocked(item.TopicID) {
			continue
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].ID > items[j].ID
		}
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})
	topics := make([]TopicInfo, 0, len(s.topics))
	for _, topic := range s.topics {
		if s.incognitoLocked(topic.ID) {
			continue
		}
		topics = append(topics, normalizeTopicInfo(topic))
	}
	sort.Slice(topics, func(i, j int) bool {
		if topics[i].CreatedAt.Equal(topics[j].CreatedAt) {
			return topics[i].ID < topics[j].ID
		}
		return topics[i].CreatedAt.Before(topics[j].CreatedAt)
	})
	triggers := make(map[string]TaskTrigger, len(s.triggers))
	for id, trigger := range s.triggers {
		if taskdomain.HasTaskTrigger(trigger) && !s.incognitoLocked(s.items[id].TopicID) {
			triggers[id] = taskdomain.NormalizeTaskTrigger(trigger)
		}
	}
	err := saveTaskProjectionSnapshot(rootDir, taskProjectionSnapshot{
		UpdatedAt: now,
		Cursor:    cursor,
		Items:     items,
		Topics:    topics,
		Triggers:  triggers,
	})
	if err == nil && filepath.Clean(rootDir) == filepath.Clean(s.rootDir) {
		s.savedSnapshotCursor = cursor
		s.hasSavedSnapshot = true
	}
	return err
}

// FlushSnapshot checkpoints projection.json if new journal events were recorded since the last
// saved snapshot, so the next startup needs neither journal replay nor a projection rewrite.
func (s *ConsoleFileStore) FlushSnapshot() error {
	if s == nil {
		return nil
	}
	unlock, err := s.lockShared()
	if err != nil {
		return err
	}
	defer unlock()
	if !s.persist || (s.hasSavedSnapshot && s.projectionCursor == s.savedSnapshotCursor) {
		return nil
	}
	err = s.persistSnapshotLocked(time.Now().UTC())
	s.projectionErr = err
	return err
}

func (s *ConsoleFileStore) seedJournalLocked(journal *domainjournal.Journal, now time.Time) (domainjournal.Cursor, error) {
	if journal == nil {
		return domainjournal.Cursor{}, fmt.Errorf("journal is required")
	}
	cursor := domainjournal.Cursor{}
	topics := make([]TopicInfo, 0, len(s.topics))
	for _, topic := range s.topics {
		if s.incognitoLocked(topic.ID) {
			continue
		}
		topics = append(topics, normalizeTopicInfo(topic))
	}
	sort.Slice(topics, func(i, j int) bool {
		if topics[i].CreatedAt.Equal(topics[j].CreatedAt) {
			return topics[i].ID < topics[j].ID
		}
		return topics[i].CreatedAt.Before(topics[j].CreatedAt)
	})
	for _, topic := range topics {
		if strings.TrimSpace(topic.ID) == "" {
			continue
		}
		next, err := taskdomain.AppendJournalEvent(journal, s.target, taskdomain.JournalTypeTopicUpsert, now, TaskTrigger{}, nil, &topic)
		if err != nil {
			return domainjournal.Cursor{}, err
		}
		cursor = next
	}

	items := make([]TaskInfo, 0, len(s.items))
	for _, item := range s.items {
		if s.incognitoLocked(item.TopicID) {
			continue
		}
		items = append(items, normalizeConsoleTaskInfo(item))
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].ID < items[j].ID
		}
		return items[i].CreatedAt.Before(items[j].CreatedAt)
	})
	for _, item := range items {
		if strings.TrimSpace(item.ID) == "" {
			continue
		}
		next, err := taskdomain.AppendJournalEvent(journal, s.target, taskdomain.JournalTypeTaskUpsert, now, s.triggerForTaskLocked(item.ID, TaskTrigger{}), &item, nil)
		if err != nil {
			return domainjournal.Cursor{}, err
		}
		cursor = next
	}
	return cursor, nil
}

// newTopicAvatarLocked draws the avatar of a topic being created, with a name the other topics'
// avatars do not have while one is left.
func (s *ConsoleFileStore) newTopicAvatarLocked() *TopicAvatar {
	return s.newTopicAvatarWithRoleLocked("")
}

func (s *ConsoleFileStore) workingTopicAvatarsLocked() []TopicAvatar {
	busy := map[string]bool{}
	for _, item := range s.items {
		if activeConsoleTask(item) {
			busy[item.TopicID] = true
		}
	}
	working := make([]TopicAvatar, 0, len(busy))
	for id := range busy {
		if topic, ok := s.topics[id]; ok && topic.Avatar != nil && !topicDeleted(topic) {
			working = append(working, *topic.Avatar)
		}
	}
	return working
}

func (s *ConsoleFileStore) newExplicitRoleTopicAvatarLocked(setID string, role taskdomain.AvatarRole) *TopicAvatar {
	avatar := taskdomain.NewRoleTopicAvatar(s.workingTopicAvatarsLocked(), setID, role)
	return &avatar
}

// newTopicAvatarWithRoleLocked is newTopicAvatarLocked with the role the avatar was given. With the
// avatars on a role set the avatar takes that role, or the set's first when nobody chose one, and
// goes by the role's name: "Builder", or "Builder-2" while another topic's Builder is at work.
func (s *ConsoleFileStore) newTopicAvatarWithRoleLocked(roleID string) *TopicAvatar {
	trimmedRoleID := strings.TrimSpace(roleID)
	if s.avatarRoles != nil {
		if set := s.avatarRoles(); set != nil {
			if role, ok := set.Role(trimmedRoleID); ok {
				avatar := s.newExplicitRoleTopicAvatarLocked(set.ID, role)
				avatar.RoleGiven = trimmedRoleID != "" && role.ID == trimmedRoleID
				return avatar
			}
		}
	}
	taken := make([]TopicAvatar, 0, len(s.topics))
	for _, topic := range s.topics {
		if topic.Avatar != nil && !topicDeleted(topic) {
			taken = append(taken, *topic.Avatar)
		}
	}
	set := ""
	if s.avatarNameSet != nil {
		set = s.avatarNameSet()
	}
	avatar := taskdomain.NewTopicAvatar(taken, set)
	return &avatar
}

func (s *ConsoleFileStore) ensureTopicLocked(topicID string, title string, now time.Time, touch bool) TopicInfo {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		topicID = ConsoleDefaultTopicID
	}
	topic, ok := s.topics[topicID]
	topic = nextConsoleTopic(topic, ok, topicID, title, now, touch)
	s.topics[topicID] = topic
	return topic
}

func nextConsoleTopic(topic TopicInfo, exists bool, topicID string, title string, now time.Time, touch bool) TopicInfo {
	title = strings.TrimSpace(title)
	if !exists {
		topic = TopicInfo{
			ID:        topicID,
			Title:     title,
			CreatedAt: nonZeroTime(now),
			UpdatedAt: nonZeroTime(now),
		}
		if topic.ID == ConsoleDefaultTopicID && topic.Title == "" {
			topic.Title = ConsoleDefaultTopicTitle
		}
		if topic.ID == ConsoleAwarenessTopicID && topic.Title == "" {
			topic.Title = ConsoleAwarenessTopicTitle
		}
		if topic.ID == ConsoleSoloTopicID && topic.Title == "" {
			topic.Title = ConsoleSoloTopicTitle
		}
		return normalizeTopicInfo(topic)
	}
	changed := false
	if title != "" && title != topic.Title {
		topic.Title = title
		topic.TitleCustomized = true
		topic.TitleRevision++
		changed = true
	}
	if touch {
		topic.UpdatedAt = nonZeroTime(now)
		changed = true
	}
	if topic.ID == ConsoleDefaultTopicID && topic.Title == "" {
		topic.Title = ConsoleDefaultTopicTitle
		changed = true
	}
	if topic.ID == ConsoleAwarenessTopicID && topic.Title == "" {
		topic.Title = ConsoleAwarenessTopicTitle
		changed = true
	}
	if changed {
		topic = normalizeTopicInfo(topic)
	}
	return topic
}

// moveAgentLinkTasksLocked moves the tasks Agent Link messages started before they had topics of
// their own out of the default topic, into their agent's topic.
func (s *ConsoleFileStore) moveAgentLinkTasksLocked() bool {
	moved := false
	for id, item := range s.items {
		if strings.TrimSpace(item.TopicID) != ConsoleDefaultTopicID {
			continue
		}
		from := agentLinkTaskSender(item, s.triggers[id])
		if from == "" {
			continue
		}
		item.TopicID = AgentLinkTopicID(from)
		s.items[id] = item
		moved = true
		topic := s.ensureTopicLocked(item.TopicID, "", item.CreatedAt, false)
		if item.CreatedAt.After(topic.UpdatedAt) {
			topic.UpdatedAt = item.CreatedAt
			s.topics[topic.ID] = topic
		}
	}
	return moved
}

// agentLinkTaskOrigin matches the ID of a task an Agent Link message started:
// al_<sender instance ID>_<message ID>.
var agentLinkTaskOrigin = regexp.MustCompile(`^al_(inst_[0-9a-f]{32})_`)

// agentLinkTaskSender returns the instance ID of the agent whose message started the task, or "".
// A finished task keeps it only in its ID: its result replaces the one that named the sender.
func agentLinkTaskSender(item TaskInfo, trigger TaskTrigger) string {
	if result, ok := item.Result.(map[string]any); ok {
		if from, _ := result["agentlink_from"].(string); strings.TrimSpace(from) != "" {
			return strings.TrimSpace(from)
		}
	}
	if trigger.Source != "agentlink" {
		return ""
	}
	if m := agentLinkTaskOrigin.FindStringSubmatch(item.ID); m != nil {
		return m[1]
	}
	return ""
}

func (s *ConsoleFileStore) pruneUnusedDefaultTopicLocked() bool {
	topic, ok := s.topics[ConsoleDefaultTopicID]
	if !ok || topicDeleted(topic) {
		return false
	}
	for _, item := range s.items {
		if strings.TrimSpace(item.TopicID) == ConsoleDefaultTopicID {
			return false
		}
	}
	delete(s.topics, ConsoleDefaultTopicID)
	return true
}

func (s *ConsoleFileStore) normalizeTopicIDLocked(topicID string) string {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return ConsoleDefaultTopicID
	}
	return topicID
}

func (s *ConsoleFileStore) triggerForTaskLocked(taskID string, trigger TaskTrigger) TaskTrigger {
	if taskdomain.HasTaskTrigger(trigger) {
		return taskdomain.NormalizeTaskTrigger(trigger)
	}
	if saved, ok := s.triggers[taskID]; ok && taskdomain.HasTaskTrigger(saved) {
		return saved
	}
	return TaskTrigger{}
}

func consoleStoreTarget(target string) string {
	if target = strings.TrimSpace(target); target != "" {
		return target
	}
	return "console"
}

func buildConsoleTopicID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

func cleanOptionalPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}

func sameConsoleJournalStorage(oldJournal *domainjournal.Journal, oldDir string, nextJournal *domainjournal.Journal, nextDir string) bool {
	if oldDir != "" && nextDir != "" {
		return oldDir == nextDir
	}
	return oldJournal != nil && oldJournal == nextJournal
}

func normalizeLegacyConsoleTopicID(topicID string) string {
	topicID = strings.TrimSpace(topicID)
	if topicID == legacyConsoleHeartbeatTopicID {
		return ConsoleAwarenessTopicID
	}
	return topicID
}

func normalizeLegacyConsoleTaskInfo(info TaskInfo) TaskInfo {
	info.TopicID = normalizeLegacyConsoleTopicID(info.TopicID)
	return normalizeConsoleTaskInfo(info)
}

func normalizeLegacyConsoleTopicInfo(topic TopicInfo) TopicInfo {
	topic.ID = normalizeLegacyConsoleTopicID(topic.ID)
	topic = normalizeTopicInfo(topic)
	if topic.ID == ConsoleAwarenessTopicID && strings.EqualFold(topic.Title, legacyConsoleHeartbeatTitle) {
		topic.Title = ConsoleAwarenessTopicTitle
	}
	return topic
}

func normalizeConsoleTaskInfo(info TaskInfo) TaskInfo {
	info.Attachments = append([]taskdomain.FileAttachment(nil), info.Attachments...)
	info.ID = strings.TrimSpace(info.ID)
	info.Task = strings.TrimSpace(info.Task)
	info.Model = strings.TrimSpace(info.Model)
	info.Timeout = strings.TrimSpace(info.Timeout)
	info.Error = strings.TrimSpace(info.Error)
	info.TopicID = strings.TrimSpace(info.TopicID)
	info.SteerTargetTaskID = strings.TrimSpace(info.SteerTargetTaskID)
	if info.TopicID == "" {
		info.TopicID = ConsoleDefaultTopicID
	}
	if info.CreatedAt.IsZero() {
		info.CreatedAt = time.Now().UTC()
	} else {
		info.CreatedAt = info.CreatedAt.UTC()
	}
	info.Status, _ = taskdomain.ParseTaskStatus(string(info.Status))
	return info
}

func normalizeTopicInfo(topic TopicInfo) TopicInfo {
	topic.ID = strings.TrimSpace(topic.ID)
	topic.Title = strings.TrimSpace(topic.Title)
	topic.JobID = strings.TrimSpace(topic.JobID)
	if topic.JobID == "" {
		// A job's topic from before topics named their job: its ID is "_cron_<job id>".
		topic.JobID = CronTopicJobID(topic.ID)
	}
	if topic.ID == ConsoleAwarenessTopicID && topic.Title == "" {
		topic.Title = ConsoleAwarenessTopicTitle
	}
	if topic.ID == ConsoleSoloTopicID && topic.Title == "" {
		topic.Title = ConsoleSoloTopicTitle
	}
	topic.StartedFrom = strings.TrimSpace(topic.StartedFrom)
	topic.ModelProfile = strings.TrimSpace(topic.ModelProfile)
	if IsReservedTopicID(topic.ID) {
		topic.Coder = nil
		topic.ModelProfile = ""
	} else if norm, err := taskdomain.NormalizeTopicCoder(topic.Coder); err == nil {
		topic.Coder = norm
	} else {
		topic.Coder = nil
	}
	if topic.Coder != nil {
		topic.ModelProfile = ""
	}
	topic.Avatar = taskdomain.NormalizeTopicAvatar(topic.ID, topic.Avatar)
	if topic.LLMTitleGeneratedAt != nil {
		generatedAt := topic.LLMTitleGeneratedAt.UTC()
		topic.LLMTitleGeneratedAt = &generatedAt
	}
	topic.CreatedAt = nonZeroTime(topic.CreatedAt)
	topic.UpdatedAt = nonZeroTime(topic.UpdatedAt)
	if topic.UpdatedAt.Before(topic.CreatedAt) {
		topic.UpdatedAt = topic.CreatedAt
	}
	if topic.DeletedAt != nil {
		deletedAt := topic.DeletedAt.UTC()
		topic.DeletedAt = &deletedAt
	}
	return topic
}

func topicDeleted(topic TopicInfo) bool {
	return topic.DeletedAt != nil
}

func nonZeroTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC()
	}
	return t.UTC()
}
