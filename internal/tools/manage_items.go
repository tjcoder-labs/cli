package tools

import (
	"fmt"
	"strings"
	"time"

	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/tracking"
)

// ManageItems is a generic tool for creating, updating, listing, and deleting
// trackable objects (tasks, articles, reminders, etc.). The operation is
// determined by the "action" parameter, and the object type by "type" parameter.
type ManageItems struct {
	trackerRegistry *tracking.Registry
	sessionState    *session.State // Pointer to allow mutations
	// sessionPath, when non-empty, is the on-disk session.json. It makes the
	// on-disk copy the source of truth: reads reload from disk first, and
	// writes save the merged result back immediately, so a tools-only
	// connector never clobbers a running TUI's edits and vice versa.
	sessionPath string
}

// NewManageItems creates a new item management tool.
func NewManageItems(registry *tracking.Registry, sessionState *session.State) *ManageItems {
	return &ManageItems{
		trackerRegistry: registry,
		sessionState:    sessionState,
	}
}

// WithSessionPath sets the session.json path this tool reloads from and saves
// to. Without it the tool only mutates the in-memory pointer and the caller is
// responsible for persisting.
func (m *ManageItems) WithSessionPath(path string) *ManageItems {
	m.sessionPath = path
	return m
}

// reload refreshes the tracked slices from disk so a read or write always sees
// the latest copy another process may have saved. Only tasks, memories,
// articles, background jobs and tombstones are touched: history, transcript
// and reasoning are owned by the running turn and must not be overwritten.
func (m *ManageItems) reload() {
	if m.sessionPath == "" {
		return
	}
	disk, exists, err := session.LoadFile(m.sessionPath)
	if err != nil || !exists {
		return
	}
	cur := *m.sessionState
	deletedTasks := session.UnionTombstones(disk.DeletedTasks, cur.DeletedTasks)
	deletedMemories := session.UnionTombstones(disk.DeletedMemories, cur.DeletedMemories)
	cur.Tasks = session.MergeTasks(disk.Tasks, cur.Tasks, deletedTasks)
	cur.Memories = session.MergeMemories(disk.Memories, cur.Memories, deletedMemories)
	cur.Articles = session.MergeArticles(disk.Articles, cur.Articles)
	cur.BackgroundJobs = session.MergeBackgroundJobs(disk.BackgroundJobs, cur.BackgroundJobs)
	cur.DeletedTasks = deletedTasks
	cur.DeletedMemories = deletedMemories
	*m.sessionState = cur
}

// persist writes the tracked slices back to disk, merged by id with whatever is
// already there, so this writer never overwrites another's edits or deletes.
func (m *ManageItems) persist() error {
	if m.sessionPath == "" {
		return nil
	}
	return session.MergeItemsSave(m.sessionPath, *m.sessionState)
}

// Name returns the tool name.
func (m *ManageItems) Name() string {
	return "manage_items"
}

// Description returns the tool description.
func (m *ManageItems) Description() string {
	return `Manage trackable objects: tasks, memories, articles, reminders. Operations:
- "create": Create a new item. Requires "type" and "data" (object with creation fields).
- "list": List all items of a given type. Requires "type".
- "get": Retrieve a single item by ID. Requires "type" and "id".
- "update": Modify an existing item. Requires "type", "id", and "data" (partial object with fields to update).
- "delete": Remove an item by ID. Requires "type" and "id".
Example: {"action":"create","type":"task","data":{"title":"Fix bug #42"}}

When to use tasks:
- Break multi-step requests into tasks BEFORE starting work; create one task per distinct deliverable.
- Mark a task "doing" when you start it and "done" when you finish (action=update, data={"status":"done"}).
- Reference the active [tasks] block in your system prompt; work the highest-priority open task unless the user redirects you.
- Never leave work half-done without recording state in tasks.

When to use memories:
- Store durable facts the user wants you to remember across turns (preferences, credentials locations, decisions) as type=memory.
- Update or delete a memory when it becomes stale rather than duplicating it.

After ANY create/update/delete of a task or memory, immediately call ui_control (action=show, panel=tasks) — or panel=memories for memories — in the same turn so the user sees the refreshed pane.`
}

// Schema returns the JSON schema for tool arguments.
func (m *ManageItems) Schema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"action": map[string]interface{}{
				"type":        "string",
				"description": "Operation: create, list, get, find, update, or delete",
				"enum":        []string{"create", "list", "get", "find", "update", "delete"},
			},
			"type": map[string]interface{}{
				"type":        "string",
				"description": "Object type: task, article, reminder, etc.",
			},
			"id": map[string]interface{}{
				"description": "Object ID (for get, update, delete). Optional if title is given.",
			},
			"title": map[string]interface{}{
				"type":        "string",
				"description": "Title (or substring) to locate an object by, in place of id (find/get/update/delete)",
			},
			"query": map[string]interface{}{
				"type":        "string",
				"description": "Alias for title when searching",
			},
			"data": map[string]interface{}{
				"type":        "object",
				"description": "Object data (for create and update)",
			},
		},
		"required": []string{"action", "type"},
	}
}

// Call executes the requested item management operation.
func (m *ManageItems) Call(args map[string]interface{}) (string, error) {
	action, _ := args["action"].(string)
	typeName, _ := args["type"].(string)

	if typeName == "" {
		return "", fmt.Errorf("type is required")
	}

	// The on-disk copy is the source of truth: refresh before any read or
	// write so this call sees edits another process (the TUI) just saved.
	m.reload()

	tracker := m.trackerRegistry.Get(typeName)
	if tracker == nil {
		return "", fmt.Errorf("unknown item type %q (available: %s)", typeName, strings.Join(m.trackerRegistry.Types(), ", "))
	}

	switch strings.ToLower(strings.TrimSpace(action)) {
	case "create":
		return m.handleCreate(tracker, args)
	case "list":
		return m.handleList(tracker)
	case "find":
		return m.handleFind(tracker, args)
	case "get":
		return m.handleGet(tracker, args)
	case "update":
		return m.handleUpdate(tracker, args)
	case "delete":
		return m.handleDelete(tracker, args)
	default:
		return "", fmt.Errorf("unknown action %q (valid: create, list, get, find, update, delete)", action)
	}
}

// resolveID returns the given id, or when id is empty/absent resolves `title`
// (or `query`) to a unique item by case-insensitive substring match on the
// formatted title. Returns the canonical ID. The TUI truncates/pads task IDs
// for display, so agents frequently know the title but not the exact ULID.
func (m *ManageItems) resolveID(tracker tracking.Tracker, args map[string]interface{}) (string, error) {
	id, _ := args["id"].(string)
	id = strings.TrimRight(id, "\x00")
	if strings.TrimSpace(id) != "" {
		return id, nil
	}
	title, _ := args["title"].(string)
	if title == "" {
		title, _ = args["query"].(string)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return "", fmt.Errorf("id (or title) is required")
	}
	needle := strings.ToLower(title)
	var matches []string
	for _, item := range tracker.List(*m.sessionState) {
		formatted := tracker.Format(item)
		// Format is "[status] Title (ID)"; extract the ID in the tail.
		if strings.Contains(strings.ToLower(formatted), needle) {
			if idx := strings.LastIndex(formatted, "("); idx >= 0 {
				if tail := formatted[idx+1:]; strings.HasSuffix(tail, ")") {
					matches = append(matches, strings.TrimSuffix(tail, ")"))
				}
			}
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no %s matches title %q", tracker.Type(), title)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("title %q matches %d %ss; be more specific or use exact id", title, len(matches), tracker.Type())
	}
}

// handleFind lists items whose title contains the query (substring, case-insensitive).
func (m *ManageItems) handleFind(tracker tracking.Tracker, args map[string]interface{}) (string, error) {
	query, _ := args["title"].(string)
	if query == "" {
		query, _ = args["query"].(string)
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return "", fmt.Errorf("title (or query) is required for find")
	}
	var b strings.Builder
	n := 0
	for _, item := range tracker.List(*m.sessionState) {
		formatted := tracker.Format(item)
		if strings.Contains(strings.ToLower(formatted), query) {
			b.WriteString("  - " + formatted + "\n")
			n++
		}
	}
	if n == 0 {
		return fmt.Sprintf("No %ss match %q", tracker.Type(), query), nil
	}
	return fmt.Sprintf("Found %d %ss matching %q:\n%s", n, tracker.Type(), query, b.String()), nil
}

func (m *ManageItems) handleCreate(tracker tracking.Tracker, args map[string]interface{}) (string, error) {
	var data map[string]interface{}
	if v, ok := args["data"]; ok {
		if d, ok := v.(map[string]interface{}); ok {
			data = d
		}
	}
	if data == nil {
		data = make(map[string]interface{})
	}

	newState, obj, err := tracker.Create(*m.sessionState, data)
	if err != nil {
		return "", err
	}

	// Persist the updated state immediately, merged with the on-disk copy.
	*m.sessionState = newState
	if err := m.persist(); err != nil {
		return "", err
	}

	return fmt.Sprintf("Created %s: %s", tracker.Type(), tracker.Format(obj)), nil
}

func (m *ManageItems) handleList(tracker tracking.Tracker) (string, error) {
	items := tracker.List(*m.sessionState)
	if len(items) == 0 {
		return fmt.Sprintf("No %ss found", tracker.Type()), nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Found %d %ss:\n", len(items), tracker.Type()))
	for _, item := range items {
		b.WriteString(fmt.Sprintf("  - %s\n", tracker.Format(item)))
	}
	return b.String(), nil
}

func (m *ManageItems) handleGet(tracker tracking.Tracker, args map[string]interface{}) (string, error) {
	id, err := m.resolveID(tracker, args)
	if err != nil {
		return "", err
	}

	obj := tracker.Get(*m.sessionState, id)
	if obj == nil {
		return "", fmt.Errorf("%s not found", tracker.Type())
	}

	return fmt.Sprintf("Found %s: %s", tracker.Type(), tracker.Format(obj)), nil
}

func (m *ManageItems) handleUpdate(tracker tracking.Tracker, args map[string]interface{}) (string, error) {
	id, err := m.resolveID(tracker, args)
	if err != nil {
		return "", err
	}

	var data map[string]interface{}
	if v, ok := args["data"]; ok {
		if d, ok := v.(map[string]interface{}); ok {
			data = d
		}
	}
	if data == nil {
		data = make(map[string]interface{})
	}

	newState, obj, err := tracker.Update(*m.sessionState, id, data)
	if err != nil {
		return "", err
	}

	// Persist the updated state immediately, merged with the on-disk copy.
	*m.sessionState = newState
	if err := m.persist(); err != nil {
		return "", err
	}

	return fmt.Sprintf("Updated %s: %s", tracker.Type(), tracker.Format(obj)), nil
}

func (m *ManageItems) handleDelete(tracker tracking.Tracker, args map[string]interface{}) (string, error) {
	id, err := m.resolveID(tracker, args)
	if err != nil {
		return "", err
	}

	newState, ok, err := tracker.Delete(*m.sessionState, id)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%s not found", tracker.Type())
	}

	// Persist the updated state immediately, merged with the on-disk copy.
	// Record a tombstone so a stale copy elsewhere cannot resurrect the item.
	*m.sessionState = newState
	m.recordTombstone(tracker.Type(), id)
	if err := m.persist(); err != nil {
		return "", err
	}

	return fmt.Sprintf("Deleted %s %s", tracker.Type(), id), nil
}

// recordTombstone notes an id deleted at the current time so merges can keep
// the delete even when another writer holds a stale copy that still lists it.
func (m *ManageItems) recordTombstone(typeName, id string) {
	now := time.Now().UTC().Format(time.RFC3339)
	switch typeName {
	case "task":
		if m.sessionState.DeletedTasks == nil {
			m.sessionState.DeletedTasks = map[string]string{}
		}
		m.sessionState.DeletedTasks[id] = now
	case "memory":
		if m.sessionState.DeletedMemories == nil {
			m.sessionState.DeletedMemories = map[string]string{}
		}
		m.sessionState.DeletedMemories[id] = now
	}
}
