package memory

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	DefaultMaxEpisodes      = 2048
	DefaultTier3TokenBudget = 1000
	OutcomeSuccess          = "success"
	OutcomeRepaired         = "repaired"
	OutcomeFailed           = "failed"
	episodesLedgerFilename  = "episodes.jsonl"
	estimatedCharsPerToken  = 4
)

// Episode captures a structured reasoning trace from a completed or repaired turn/mission.
type Episode struct {
	ID             string    `json:"id"`
	Timestamp      time.Time `json:"timestamp"`
	SessionKey     string    `json:"session_key"`
	TaskIntent     string    `json:"task_intent"`
	ToolSkillChain []string  `json:"tool_skill_chain,omitempty"`
	Outcome        string    `json:"outcome"` // success | repaired | failed
	RootCause      string    `json:"root_cause,omitempty"`
	VerifiedLesson string    `json:"verified_lesson"`
	LatencyMs      int64     `json:"latency_ms"`
	TokensUsed     int       `json:"tokens_used"`
	Pinned         bool      `json:"pinned"`
}

// EpisodePatch represents mutable fields editable via Mission Control.
type EpisodePatch struct {
	Pinned         *bool   `json:"pinned,omitempty"`
	VerifiedLesson *string `json:"verified_lesson,omitempty"`
	RootCause      *string `json:"root_cause,omitempty"`
}

// RecallResult wraps a recalled episode with its hybrid relevance score.
type RecallResult struct {
	Episode Episode `json:"episode"`
	Score   float64 `json:"score"`
}

type epPosting struct {
	slot uint32
	tf   uint16
}

type recallScratch struct {
	scores  []float64
	touched []uint32
}

var recallScratchPool = sync.Pool{
	New: func() any {
		return &recallScratch{
			scores:  make([]float64, 0, 256),
			touched: make([]uint32, 0, 256),
		}
	},
}

// EpisodicStore is a bounded, zero-CGO episodic reasoning memory backed by
// an append-only JSONL ledger and a fixed-capacity in-memory inverted index.
type EpisodicStore struct {
	mu          sync.RWMutex
	ledgerPath  string
	maxEntries  int
	enabled     atomic.Bool
	tokenBudget atomic.Int64

	order       []string           // insertion order (oldest -> newest) for bounded eviction
	slotDocs    []Episode          // dense parallel slice aligned with order for O(1) recall
	slotLengths []int              // dense parallel doc token lengths
	episodes    map[string]Episode // id -> Episode
	idToSlot    map[string]uint32  // id -> slot index
	sumDocLen   int
	invertedIdx map[string][]epPosting // term -> dense slot postings
	pinnedIDs   map[string]struct{}

	// Async distillation synchronization for SIGUSR2 FlushAllState
	asyncWG sync.WaitGroup
	seq     atomic.Uint64
}

// NewEpisodicStore creates or loads a bounded EpisodicStore inside workspace/memory/episodes.jsonl.
func NewEpisodicStore(workspace string, maxEntries int) *EpisodicStore {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEpisodes
	}
	var ledgerPath string
	if workspace != "" {
		ledgerPath = filepath.Join(workspace, "memory", episodesLedgerFilename)
	}
	s := &EpisodicStore{
		ledgerPath:  ledgerPath,
		maxEntries:  maxEntries,
		order:       make([]string, 0, min(maxEntries, 256)),
		slotDocs:    make([]Episode, 0, min(maxEntries, 256)),
		slotLengths: make([]int, 0, min(maxEntries, 256)),
		episodes:    make(map[string]Episode, min(maxEntries, 256)),
		idToSlot:    make(map[string]uint32, min(maxEntries, 256)),
		invertedIdx: make(map[string][]epPosting, 512),
		pinnedIDs:   make(map[string]struct{}),
	}
	s.enabled.Store(true)
	s.tokenBudget.Store(DefaultTier3TokenBudget)
	if ledgerPath != "" {
		_ = s.loadFromDisk()
	}
	return s
}

func (s *EpisodicStore) SetEnabled(enabled bool) { s.enabled.Store(enabled) }
func (s *EpisodicStore) IsEnabled() bool         { return s.enabled.Load() }

func (s *EpisodicStore) SetTokenBudget(maxTokens int) {
	if maxTokens > 0 {
		s.tokenBudget.Store(int64(maxTokens))
	}
}

func (s *EpisodicStore) TokenBudget() int {
	v := int(s.tokenBudget.Load())
	if v <= 0 {
		return DefaultTier3TokenBudget
	}
	return v
}

// Add inserts an episode into the bounded index and appends it atomically to episodes.jsonl.
func (s *EpisodicStore) Add(ep Episode) (Episode, error) {
	if ep.ID == "" {
		n := s.seq.Add(1)
		ep.ID = fmt.Sprintf("ep-%d-%d", time.Now().UnixMilli(), n)
	}
	if ep.Timestamp.IsZero() {
		ep.Timestamp = time.Now().UTC()
	}
	if ep.Outcome == "" {
		ep.Outcome = OutcomeSuccess
	}

	s.mu.Lock()
	evicted := s.indexEpisodeLocked(ep)
	var err error
	if s.ledgerPath != "" {
		if evicted {
			err = s.rewriteDiskLocked()
		} else {
			err = s.appendDiskLocked(ep)
		}
	}
	s.mu.Unlock()
	return ep, err
}

// AddAsync records an episode asynchronously without blocking streaming TTFT.
// Call WaitFlush() during FlushAllState() to guarantee zero lost episodes on SIGUSR2.
func (s *EpisodicStore) AddAsync(ep Episode) {
	if !s.enabled.Load() {
		return
	}
	s.asyncWG.Add(1)
	go func() {
		defer s.asyncWG.Done()
		_, _ = s.Add(ep)
	}()
}

// WaitFlush waits for all in-flight asynchronous episode writes to complete.
func (s *EpisodicStore) WaitFlush() {
	s.asyncWG.Wait()
}

// Recall performs hybrid <2ms scoring combining BM25 token overlap, recency decay,
// Pinned boost, and failed/repaired warning priority using dense pooled slot scoring.
func (s *EpisodicStore) Recall(query string, limit int) []RecallResult {
	if !s.enabled.Load() || limit <= 0 {
		return nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	docCount := len(s.slotDocs)
	if docCount == 0 {
		return nil
	}

	qTokens := tokenizeASCII(query)
	sc := recallScratchPool.Get().(*recallScratch)
	if cap(sc.scores) < docCount {
		sc.scores = make([]float64, docCount)
	} else {
		sc.scores = sc.scores[:docCount]
	}
	touched := sc.touched[:0]

	avgDocLen := float64(s.sumDocLen) / float64(docCount)
	if avgDocLen <= 0 {
		avgDocLen = 1.0
	}
	const k1 = 1.2
	const b = 0.75
	invAvg := b / avgDocLen
	oneMinusB := 1.0 - b
	k1Plus1 := k1 + 1.0

	for _, term := range qTokens {
		postings := s.invertedIdx[term]
		df := len(postings)
		if df == 0 {
			continue
		}
		idf := math.Log((float64(docCount)-float64(df)+0.5)/(float64(df)+0.5) + 1.0)
		for _, p := range postings {
			if sc.scores[p.slot] == 0 {
				touched = append(touched, p.slot)
			}
			tf := float64(p.tf)
			dl := float64(s.slotLengths[p.slot])
			sc.scores[p.slot] += idf * ((tf * k1Plus1) / (tf + k1*(oneMinusB+dl*invAvg)))
		}
	}

	// Ensure pinned corporate rules are always considered even on sparse lexical overlap
	for id := range s.pinnedIDs {
		if slot, ok := s.idToSlot[id]; ok && int(slot) < docCount {
			if sc.scores[slot] == 0 {
				sc.scores[slot] = 0.5
				touched = append(touched, slot)
			}
		}
	}

	if len(touched) == 0 {
		sc.touched = touched[:0]
		recallScratchPool.Put(sc)
		return nil
	}

	nowUnix := time.Now().Unix()
	type topEntry struct {
		slot  uint32
		score float64
	}
	top := make([]topEntry, 0, min(limit, len(touched)))

	for _, slot := range touched {
		base := sc.scores[slot]
		sc.scores[slot] = 0 // Reset slot immediately for next pooled call

		ep := &s.slotDocs[slot]
		score := base
		ageSec := float64(nowUnix - ep.Timestamp.Unix())
		if ageSec < 0 {
			ageSec = 0
		}
		recency := 1.0 / (1.0 + ageSec/1209600.0) // 14-day half-life
		score *= (0.7 + 0.3*recency)
		if ep.Pinned {
			score += 3.0
		}
		if ep.Outcome == OutcomeFailed || ep.Outcome == OutcomeRepaired {
			score += 1.2
		}

		if len(top) < limit {
			top = append(top, topEntry{slot: slot, score: score})
			for j := len(top) - 1; j > 0 && top[j].score > top[j-1].score; j-- {
				top[j], top[j-1] = top[j-1], top[j]
			}
		} else if score > top[limit-1].score {
			top[limit-1] = topEntry{slot: slot, score: score}
			for j := limit - 1; j > 0 && top[j].score > top[j-1].score; j-- {
				top[j], top[j-1] = top[j-1], top[j]
			}
		}
	}

	sc.touched = touched[:0]
	if cap(sc.scores) <= 16384 {
		recallScratchPool.Put(sc)
	}

	out := make([]RecallResult, len(top))
	for i, c := range top {
		out[i] = RecallResult{
			Episode: cloneEpisode(s.slotDocs[c.slot]),
			Score:   c.score,
		}
	}
	return out
}

// FormatForTier3 renders recalled episodes into a compact Tier-3 prompt block strictly
// bounded by maxTokens (estimated at 4 chars/token) with UTF-8 rune-safe truncation.
func (s *EpisodicStore) FormatForTier3(query string, maxTokens int) string {
	if !s.enabled.Load() {
		return ""
	}
	if maxTokens <= 0 {
		maxTokens = s.TokenBudget()
	}
	recalled := s.Recall(query, 8)
	if len(recalled) == 0 {
		return ""
	}

	maxChars := maxTokens * estimatedCharsPerToken
	var sb strings.Builder
	header := "## Episodic Reasoning Memory\n"
	if len(header) >= maxChars {
		return ""
	}
	sb.WriteString(header)

	written := 0
	for _, r := range recalled {
		ep := r.Episode
		pinTag := ""
		if ep.Pinned {
			pinTag = "[PINNED] "
		}
		tools := ""
		if len(ep.ToolSkillChain) > 0 {
			tools = " via [" + strings.Join(ep.ToolSkillChain, " -> ") + "]"
		}
		line := fmt.Sprintf("- %s(%s) %s%s => %s\n",
			pinTag, strings.ToUpper(ep.Outcome), ep.TaskIntent, tools, ep.VerifiedLesson)
		if sb.Len()+len(line) > maxChars {
			if written == 0 {
				avail := maxChars - sb.Len()
				if avail > 16 {
					sb.WriteString(truncateUTF8(line, avail-4))
					sb.WriteString("...\n")
					written++
				}
			}
			break
		}
		sb.WriteString(line)
		written++
	}
	if written == 0 {
		return ""
	}
	return strings.TrimRight(sb.String(), "\n")
}

// List returns episodes filtered by optional outcome and search query, paginated newest first.
func (s *EpisodicStore) List(outcome, query string, offset, limit int) ([]Episode, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	qLower := strings.ToLower(strings.TrimSpace(query))
	outcomeLower := strings.ToLower(strings.TrimSpace(outcome))

	matched := make([]Episode, 0, len(s.order))
	for i := len(s.order) - 1; i >= 0; i-- {
		ep, ok := s.episodes[s.order[i]]
		if !ok {
			continue
		}
		if outcomeLower != "" && outcomeLower != "all" && strings.ToLower(ep.Outcome) != outcomeLower {
			continue
		}
		if qLower != "" {
			haystack := strings.ToLower(ep.TaskIntent + " " + ep.VerifiedLesson + " " + ep.RootCause + " " + strings.Join(ep.ToolSkillChain, " "))
			if !strings.Contains(haystack, qLower) {
				continue
			}
		}
		matched = append(matched, cloneEpisode(ep))
	}

	total := len(matched)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []Episode{}, total
	}
	if limit <= 0 {
		limit = 50
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return matched[offset:end], total
}

// Get returns a copy of an episode by ID.
func (s *EpisodicStore) Get(id string) (Episode, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ep, ok := s.episodes[id]
	if !ok {
		return Episode{}, false
	}
	return cloneEpisode(ep), true
}

// Update modifies pin status, verified lesson, or root cause and persists atomically.
func (s *EpisodicStore) Update(id string, patch EpisodePatch) (Episode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ep, ok := s.episodes[id]
	if !ok {
		return Episode{}, fmt.Errorf("episode %q not found", id)
	}
	if patch.Pinned != nil {
		ep.Pinned = *patch.Pinned
		if ep.Pinned {
			s.pinnedIDs[id] = struct{}{}
		} else {
			delete(s.pinnedIDs, id)
		}
	}
	if patch.VerifiedLesson != nil {
		ep.VerifiedLesson = *patch.VerifiedLesson
	}
	if patch.RootCause != nil {
		ep.RootCause = *patch.RootCause
	}

	s.episodes[id] = ep
	s.rebuildInvertedIndexLocked()
	if s.ledgerPath != "" {
		if err := s.rewriteDiskLocked(); err != nil {
			return cloneEpisode(ep), err
		}
	}
	return cloneEpisode(ep), nil
}

// Delete removes an episode by ID and rewrites the JSONL ledger atomically.
func (s *EpisodicStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.episodes[id]; !ok {
		return fmt.Errorf("episode %q not found", id)
	}
	delete(s.episodes, id)
	delete(s.pinnedIDs, id)
	for i, oid := range s.order {
		if oid == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	s.rebuildInvertedIndexLocked()
	if s.ledgerPath != "" {
		return s.rewriteDiskLocked()
	}
	return nil
}

// PruneFailed deletes all unpinned episodes with outcome == "failed" and returns count removed.
func (s *EpisodicStore) PruneFailed() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	removed := 0
	kept := make([]string, 0, len(s.order))
	for _, id := range s.order {
		ep, ok := s.episodes[id]
		if !ok {
			continue
		}
		if ep.Outcome == OutcomeFailed && !ep.Pinned {
			delete(s.episodes, id)
			removed++
			continue
		}
		kept = append(kept, id)
	}
	if removed == 0 {
		return 0, nil
	}
	s.order = kept
	s.rebuildInvertedIndexLocked()
	if s.ledgerPath != "" {
		if err := s.rewriteDiskLocked(); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// Count returns total in-memory episodes.
func (s *EpisodicStore) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.episodes)
}

func (s *EpisodicStore) indexEpisodeLocked(ep Episode) (evicted bool) {
	if _, exists := s.episodes[ep.ID]; exists {
		s.episodes[ep.ID] = ep
		if ep.Pinned {
			s.pinnedIDs[ep.ID] = struct{}{}
		} else {
			delete(s.pinnedIDs, ep.ID)
		}
		s.rebuildInvertedIndexLocked()
		return false
	}

	if len(s.order) >= s.maxEntries {
		evictIdx := 0
		for i, id := range s.order {
			if !s.episodes[id].Pinned {
				evictIdx = i
				break
			}
		}
		evictID := s.order[evictIdx]
		s.order = append(s.order[:evictIdx], s.order[evictIdx+1:]...)
		delete(s.episodes, evictID)
		delete(s.pinnedIDs, evictID)
		evicted = true
	}

	s.order = append(s.order, ep.ID)
	s.episodes[ep.ID] = ep
	if ep.Pinned {
		s.pinnedIDs[ep.ID] = struct{}{}
	}

	if evicted {
		s.rebuildInvertedIndexLocked()
	} else {
		slot := uint32(len(s.slotDocs))
		s.slotDocs = append(s.slotDocs, ep)
		s.slotLengths = append(s.slotLengths, 0)
		s.idToSlot[ep.ID] = slot
		s.addPostingsLocked(slot, ep)
	}
	return evicted
}

func (s *EpisodicStore) addPostingsLocked(slot uint32, ep Episode) {
	text := ep.TaskIntent + " " + ep.VerifiedLesson + " " + ep.RootCause + " " + strings.Join(ep.ToolSkillChain, " ")
	toks := tokenizeASCII(text)
	s.slotLengths[slot] = len(toks)
	s.sumDocLen += len(toks)
	if len(toks) == 0 {
		return
	}
	tf := make(map[string]uint16, len(toks)/2+1)
	for _, t := range toks {
		tf[t]++
	}
	for term, count := range tf {
		s.invertedIdx[term] = append(s.invertedIdx[term], epPosting{slot: slot, tf: count})
	}
}

func (s *EpisodicStore) rebuildInvertedIndexLocked() {
	s.invertedIdx = make(map[string][]epPosting, max(64, len(s.episodes)*4))
	s.slotDocs = make([]Episode, 0, len(s.order))
	s.slotLengths = make([]int, 0, len(s.order))
	s.idToSlot = make(map[string]uint32, len(s.order))
	s.sumDocLen = 0
	for _, id := range s.order {
		if ep, ok := s.episodes[id]; ok {
			slot := uint32(len(s.slotDocs))
			s.slotDocs = append(s.slotDocs, ep)
			s.slotLengths = append(s.slotLengths, 0)
			s.idToSlot[id] = slot
			s.addPostingsLocked(slot, ep)
		}
	}
}

func (s *EpisodicStore) loadFromDisk() error {
	f, err := os.Open(s.ledgerPath) // #nosec G304
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ep Episode
		if err := json.Unmarshal([]byte(line), &ep); err != nil || ep.ID == "" {
			continue
		}
		s.indexEpisodeLocked(ep)
	}
	return scanner.Err()
}

func (s *EpisodicStore) appendDiskLocked(ep Episode) error {
	if err := os.MkdirAll(filepath.Dir(s.ledgerPath), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(ep)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	f, err := os.OpenFile(s.ledgerPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600) // #nosec G304
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}

func (s *EpisodicStore) rewriteDiskLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.ledgerPath), 0700); err != nil {
		return err
	}
	tmpPath := s.ledgerPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600) // #nosec G304
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	for _, id := range s.order {
		ep, ok := s.episodes[id]
		if !ok {
			continue
		}
		data, err := json.Marshal(ep)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return err
		}
		_, _ = w.Write(data)
		_ = w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, s.ledgerPath)
}

func cloneEpisode(ep Episode) Episode {
	cp := ep
	if len(ep.ToolSkillChain) > 0 {
		cp.ToolSkillChain = make([]string, len(ep.ToolSkillChain))
		copy(cp.ToolSkillChain, ep.ToolSkillChain)
	}
	return cp
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// --- Zero-regex pooled ASCII tokenizer ---

type tokSpan struct{ start, end int }
type tokScratch struct {
	buf   []byte
	spans []tokSpan
}

var tokPool = sync.Pool{
	New: func() any {
		return &tokScratch{
			buf:   make([]byte, 0, 256),
			spans: make([]tokSpan, 0, 64),
		}
	},
}

func tokenizeASCII(text string) []string {
	if len(text) == 0 {
		return nil
	}
	sc := tokPool.Get().(*tokScratch)
	buf := sc.buf[:0]
	spans := sc.spans[:0]

	inTok := false
	start := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		isLower := c >= 'a' && c <= 'z'
		isUpper := c >= 'A' && c <= 'Z'
		isDigit := c >= '0' && c <= '9'
		if isLower || isUpper || isDigit {
			if !inTok {
				start = len(buf)
				inTok = true
			}
			if isUpper {
				c += 'a' - 'A'
			}
			buf = append(buf, c)
		} else if inTok {
			if len(buf)-start >= 2 {
				spans = append(spans, tokSpan{start: start, end: len(buf)})
			}
			inTok = false
		}
	}
	if inTok && len(buf)-start >= 2 {
		spans = append(spans, tokSpan{start: start, end: len(buf)})
	}

	var out []string
	if len(spans) > 0 {
		packed := string(buf)
		out = make([]string, len(spans))
		for i, sp := range spans {
			out[i] = packed[sp.start:sp.end]
		}
	}

	if cap(buf) <= 32*1024 {
		sc.buf = buf[:0]
	} else {
		sc.buf = make([]byte, 0, 256)
	}
	if cap(spans) <= 2048 {
		sc.spans = spans[:0]
	} else {
		sc.spans = make([]tokSpan, 0, 64)
	}
	tokPool.Put(sc)
	return out
}
