package transcript

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/yuggr/transpane/internal/config"
	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/protection"
)

// Catalog discovers sessions for an interactive picker. Unlike the one-shot
// discovery functions, it remembers per-file metadata and titles so a periodic
// refresh does not reread unchanged transcripts.
type Catalog struct {
	codexRoot  string
	claudeRoot string
	source     *domain.Provider

	mu         sync.Mutex
	codexMeta  map[string]codexMetaEntry
	claudeMeta map[string]claudeMetaEntry
	titles     map[string]titleEntry
}

type fileStamp struct {
	size    int64
	modTime int64
	info    os.FileInfo
}

func (s fileStamp) matches(other fileStamp) bool {
	if s.size != other.size || s.modTime != other.modTime {
		return false
	}
	if s.info == nil || other.info == nil {
		return false
	}
	return os.SameFile(s.info, other.info)
}

type codexMetaEntry struct {
	stamp   fileStamp
	payload map[string]any
	ok      bool
}

type claudeMetaEntry struct {
	stamp   fileStamp
	cwd     *string
	version *string
	ok      bool
}

type titleEntry struct {
	stamp fileStamp
	title string
}

// NewCatalog creates an empty cache for one provider configuration.
func NewCatalog(codexRoot, claudeRoot string, source *domain.Provider) *Catalog {
	return &Catalog{
		codexRoot:  codexRoot,
		claudeRoot: claudeRoot,
		source:     source,
		codexMeta:  map[string]codexMetaEntry{},
		claudeMeta: map[string]claudeMetaEntry{},
		titles:     map[string]titleEntry{},
	}
}

// Discover returns the current sessions, optionally filtered by exact cwd,
// with deterministic titles attached. Calls are serialized so overlapping
// refresh ticks cannot multiply transcript I/O.
func (c *Catalog) Discover(cwd string) []domain.SessionInfo {
	c.mu.Lock()
	defer c.mu.Unlock()

	sessions := discoverAll(c.codexRoot, c.claudeRoot, c.source, c.readCodexMeta, c.readClaudeMeta)
	c.prune()
	if cwd != "" {
		sessions = SessionsForCwd(sessions, cwd)
	}
	for index := range sessions {
		sessions[index].Title = c.titleFor(sessions[index])
	}
	return sessions
}

// prune drops entries only when the file no longer exists as a regular file.
// Negative results stay cached too, so an excluded or malformed transcript is
// not reread on every refresh while its identity is unchanged.
func (c *Catalog) prune() {
	for path := range c.codexMeta {
		if _, ok := stampFor(path); !ok {
			delete(c.codexMeta, path)
		}
	}
	for path := range c.claudeMeta {
		if _, ok := stampFor(path); !ok {
			delete(c.claudeMeta, path)
		}
	}
	for path := range c.titles {
		if _, ok := stampFor(path); !ok {
			delete(c.titles, path)
		}
	}
}

func stampFor(path string) (fileStamp, bool) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fileStamp{}, false
	}
	return fileStamp{size: info.Size(), modTime: info.ModTime().UnixNano(), info: info}, true
}

func (c *Catalog) readCodexMeta(path string) (map[string]any, bool) {
	stamp, ok := stampFor(path)
	if !ok {
		delete(c.codexMeta, path)
		return nil, false
	}
	if cached, found := c.codexMeta[path]; found && cached.stamp.matches(stamp) {
		return cached.payload, cached.ok
	}
	payload, ok := ReadCodexMeta(path)
	c.codexMeta[path] = codexMetaEntry{stamp: stamp, payload: payload, ok: ok}
	return payload, ok
}

func (c *Catalog) readClaudeMeta(path string) (*string, *string, bool) {
	stamp, ok := stampFor(path)
	if !ok {
		delete(c.claudeMeta, path)
		return nil, nil, false
	}
	if cached, found := c.claudeMeta[path]; found && cached.stamp.matches(stamp) {
		return cached.cwd, cached.version, cached.ok
	}
	cwd, version, ok := ReadClaudeMeta(path)
	c.claudeMeta[path] = claudeMetaEntry{stamp: stamp, cwd: cwd, version: version, ok: ok}
	return cwd, version, ok
}

func (c *Catalog) titleFor(session domain.SessionInfo) string {
	stamp, ok := stampFor(session.Path)
	if !ok {
		delete(c.titles, session.Path)
		return ""
	}
	if cached, found := c.titles[session.Path]; found && cached.stamp.matches(stamp) {
		return cached.title
	}
	title := extractTitle(session)
	c.titles[session.Path] = titleEntry{stamp: stamp, title: title}
	return title
}

func extractTitle(session domain.SessionInfo) string {
	file, err := os.Open(session.Path)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	if session.Provider == domain.ProviderClaude {
		return extractClaudeTitle(file, session.ThreadID)
	}
	return extractCodexTitle(file, session.ThreadID)
}

func extractCodexTitle(file *os.File, threadID string) string {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return ""
	}
	title, halted := scanCodexTitleHead(newLineReader(file), threadID)
	if halted {
		return ""
	}
	return title
}

func scanCodexTitleHead(reader *lineReader, threadID string) (string, bool) {
	mode := HistoryModeLegacy
	extractor := NewExtractor(threadID, mode)
	consumed := 0
	lines := 0
	for {
		line, ok := nextTitleRecord(reader, &consumed, &lines)
		if !ok {
			break
		}
		record, ok := DecodeObject(line)
		if !ok {
			continue
		}
		if record["type"] == "session_meta" {
			updated, halt, handled := codexTitleMode(record, threadID, mode)
			if halt {
				return "", true
			}
			if handled {
				mode = updated
				extractor = NewExtractor(threadID, mode)
			}
			continue
		}
		if title := codexMessageTitle(extractor, record); title != "" {
			return title, false
		}
	}
	return "", false
}

// nextTitleRecord returns one complete line within the 256 KiB and line-count
// limits. It stops at the same boundaries as the reader's head scan.
func nextTitleRecord(reader *lineReader, consumed, lines *int) ([]byte, bool) {
	if *consumed >= config.TitleReadLimit || *lines >= config.TitleMaxLines {
		return nil, false
	}
	line, complete, err := reader.readLine(config.TitleReadLimit - *consumed)
	if err != nil || len(line) == 0 {
		return nil, false
	}
	*consumed += len(line)
	(*lines)++
	if !complete {
		return nil, false
	}
	return line, true
}

// codexTitleMode mirrors Reader.processSessionMeta: an ID mismatch or an
// unsupported history mode halts the session.
func codexTitleMode(record map[string]any, threadID string, current HistoryMode) (HistoryMode, bool, bool) {
	payload, _ := record["payload"].(map[string]any)
	if payload == nil {
		return current, false, false
	}
	if seen, ok := payload["id"].(string); ok && seen != "" && seen != threadID {
		return current, true, true
	}
	parsed, err := ParseHistoryMode(payload["history_mode"])
	if err != nil {
		return current, true, true
	}
	return parsed, false, true
}

func codexMessageTitle(extractor *Extractor, record map[string]any) string {
	result := extractor.Extract(record, 0)
	if result.Message == nil || result.Message.Kind != domain.MessageKindUser {
		return ""
	}
	return titleFromText(result.Message.Original)
}

func extractClaudeTitle(file *os.File, threadID string) string {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return ""
	}
	metatitle, firstUser, halted := scanClaudeTitleHead(newLineReader(file), threadID)
	if halted {
		return ""
	}
	if title, halted := claudeTailTitle(file, threadID); halted {
		return ""
	} else if title != "" {
		return title
	}
	if metatitle != "" {
		return metatitle
	}
	return firstUser
}

func scanClaudeTitleHead(reader *lineReader, threadID string) (metatitle, firstUser string, halted bool) {
	extractor := NewClaudeExtractor(threadID)
	consumed := 0
	lines := 0
	for {
		line, ok := nextTitleRecord(reader, &consumed, &lines)
		if !ok {
			break
		}
		record, ok := DecodeObject(line)
		if !ok {
			continue
		}
		if record["type"] == "ai-title" {
			metatitle = updateClaudeMetaTitle(record, threadID, metatitle)
			continue
		}
		result := extractor.Extract(record, 0)
		// Mirror Reader.processClaudeLine: a record from another session
		// halts extraction and no later record may supply a title.
		if result.Reason == "thread_mismatch" {
			return "", "", true
		}
		if firstUser == "" && result.Message != nil && result.Message.Kind == domain.MessageKindUser {
			firstUser = titleFromText(result.Message.Original)
		}
	}
	return metatitle, firstUser, false
}

func updateClaudeMetaTitle(record map[string]any, threadID, current string) string {
	if title, ok := claudeTitleRecord(record, threadID); ok {
		return title
	}
	return current
}

func claudeTailTitle(file *os.File, threadID string) (string, bool) {
	data, ok := readClaudeTail(file)
	if !ok {
		return "", false
	}
	return claudeTailRecords(data, threadID)
}

func readClaudeTail(file *os.File) ([]byte, bool) {
	info, err := file.Stat()
	if err != nil {
		return nil, false
	}
	size := info.Size()
	if size <= config.TitleReadLimit {
		// The bounded head pass already covered the whole file.
		return nil, false
	}
	offset := size - config.TitleTailLimit
	if offset < 0 {
		offset = 0
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil, false
	}
	data := make([]byte, size-offset)
	count, err := io.ReadFull(file, data)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, false
	}
	data = data[:count]
	if offset > 0 {
		newline := bytes.IndexByte(data, '\n')
		if newline < 0 {
			return nil, false
		}
		data = data[newline+1:]
	}
	return data, true
}

func claudeTailRecords(data []byte, threadID string) (string, bool) {
	extractor := NewClaudeExtractor(threadID)
	title := ""
	for len(data) > 0 {
		newline := bytes.IndexByte(data, '\n')
		if newline < 0 {
			// A record without a newline terminator is incomplete.
			break
		}
		line := data[:newline]
		data = data[newline+1:]
		if len(line) == 0 {
			continue
		}
		record, ok := DecodeObject(line)
		if !ok {
			continue
		}
		if cleaned, ok := claudeTitleRecord(record, threadID); ok {
			title = cleaned
			continue
		}
		// Mirror Reader.processClaudeLine in the bounded tail too. A record
		// from another session halts the whole title scan.
		if result := extractor.Extract(record, 0); result.Reason == "thread_mismatch" {
			return "", true
		}
	}
	return title, false
}

// claudeTitleRecord is the single validation path for ai-title records in the
// head and tail scans. It requires the same session, no internal-event flag,
// the ai-title record shape, and a usable string.
func claudeTitleRecord(record map[string]any, threadID string) (string, bool) {
	if record["type"] != "ai-title" {
		return "", false
	}
	sessionID, ok := record["sessionId"].(string)
	if !ok || sessionID == "" || sessionID != threadID {
		return "", false
	}
	if claudeFlagsExcluded(record) {
		return "", false
	}
	text, ok := record["aiTitle"].(string)
	if !ok {
		return "", false
	}
	title := titleFromText(text)
	return title, title != ""
}

// titleFromText returns the first meaningful, single display line of a
// metadata title or allowlisted user message. It never follows markup or
// internal tags and caps the preview length.
func titleFromText(text string) string {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.Trim(line, "`#>-*_= \t") == "" {
			continue
		}
		if strings.HasPrefix(line, "<") && strings.Contains(line, ">") {
			continue
		}
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		return truncateTitle(protection.RedactSecrets(line))
	}
	return ""
}

func truncateTitle(text string) string {
	runes := []rune(text)
	limit := config.TitlePreviewRunes
	if limit < 1 {
		limit = 1
	}
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}
