package knowledge

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

const (
	// BM25 parameters
	k1 = 1.2
	b  = 0.75

	// Chunking parameters
	chunkSize    = 1000 // characters
	chunkOverlap = 200  // characters
)

// Posting stores the TF for a term in a specific document/chunk.
type Posting struct {
	ChunkID string `json:"id"`
	TF      int    `json:"tf"`
}

// Index implements a simple BM25 search index.
type Index struct {
	Name        string               `json:"name"`
	Docs        map[string]Chunk     `json:"docs"`         // Map of ChunkID -> Chunk
	InvertedIdx map[string][]Posting `json:"inverted_idx"` // Map of Term -> []Posting
	DocLengths  map[string]int       `json:"doc_lengths"`  // Map of ChunkID -> WordCount
	DocCount    int                  `json:"doc_count"`
	SumDocLen   int                  `json:"sum_doc_len"` // Sum of all document lengths
	mu          sync.RWMutex
}

// NewIndex creates a new search index.
func NewIndex(name string) *Index {
	return &Index{
		Name:        name,
		Docs:        make(map[string]Chunk),
		InvertedIdx: make(map[string][]Posting),
		DocLengths:  make(map[string]int),
	}
}

// AddDocument chunks a document and adds it to the index.
func (idx *Index) AddDocument(doc Document) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	chunks := chunkText(doc.Content, chunkSize, chunkOverlap)
	for i, content := range chunks {
		chunkID := fmt.Sprintf("%s_chk_%d", doc.ID, i)
		chunk := Chunk{
			ID:         chunkID,
			DocumentID: doc.ID,
			Content:    content,
			Index:      i,
			Metadata:   doc.Metadata,
		}

		// Store chunk
		idx.Docs[chunkID] = chunk

		// Tokenize and calculate TF
		tokens := tokenize(content)
		docLen := len(tokens)
		idx.DocLengths[chunkID] = docLen
		idx.SumDocLen += docLen
		idx.DocCount++

		termFreqs := make(map[string]int, docLen/2+1)
		for _, token := range tokens {
			termFreqs[token]++
		}

		// Update inverted index with postings
		for term, count := range termFreqs {
			idx.InvertedIdx[term] = append(idx.InvertedIdx[term], Posting{
				ChunkID: chunkID,
				TF:      count,
			})
		}
	}

	return nil
}

// Search searches the index using BM25.
func (idx *Index) Search(query string, limit int) ([]SearchResult, error) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	if idx.DocCount == 0 || limit <= 0 {
		return []SearchResult{}, nil
	}

	queryTokens := tokenize(query)
	if len(queryTokens) == 0 {
		return []SearchResult{}, nil
	}

	scores := make(map[string]float64, 32)
	avgDocLen := float64(idx.SumDocLen) / float64(idx.DocCount)
	if avgDocLen == 0 {
		avgDocLen = 1
	}
	invAvgDocLen := b / avgDocLen
	oneMinusB := 1.0 - b
	k1Plus1 := k1 + 1.0

	for _, term := range queryTokens {
		// Get postings list for term
		postings := idx.InvertedIdx[term]
		docFreq := len(postings)
		if docFreq == 0 {
			continue
		}

		// IDF (Inverse Document Frequency)
		// idf = log( (N - n + 0.5) / (n + 0.5) + 1 )
		idf := math.Log((float64(idx.DocCount)-float64(docFreq)+0.5)/(float64(docFreq)+0.5) + 1)

		for _, posting := range postings {
			chunkID := posting.ChunkID
			tf := float64(posting.TF)

			// Use cached doc length
			docLen := float64(idx.DocLengths[chunkID])

			// BM25 Score formula
			numerator := tf * k1Plus1
			denominator := tf + k1*(oneMinusB+docLen*invAvgDocLen)
			scores[chunkID] += idf * (numerator / denominator)
		}
	}

	if len(scores) == 0 {
		return []SearchResult{}, nil
	}

	// Score and sort lightweight candidates first, then hydrate only top-limit results.
	type scoredChunk struct {
		chunkID string
		score   float64
	}
	candidates := make([]scoredChunk, 0, len(scores))
	for chunkID, score := range scores {
		candidates = append(candidates, scoredChunk{chunkID: chunkID, score: score})
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score // Descending
	})

	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	results := make([]SearchResult, len(candidates))
	for i, c := range candidates {
		chunk := idx.Docs[c.chunkID]
		results[i] = SearchResult{
			Chunk:      chunk,
			Score:      c.score,
			DocumentID: chunk.DocumentID,
			Source:     "chunk:" + c.chunkID,
		}
	}

	return results, nil
}

// Save persists the index to disk.
func (idx *Index) Save(dir string) error {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	if err := os.MkdirAll(dir, 0700); err != nil { // #nosec G301
		return err
	}

	filename := filepath.Join(dir, fmt.Sprintf("%s.index.json", idx.Name))
	// Gosec ignored: filename is constructed from sanitized index name and internal dir.
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600) // #nosec G304
	if err != nil {
		return err
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	// encoder.SetIndent("", "  ") // Save space
	return encoder.Encode(idx)
}

// Load loads an index from disk.
func LoadIndex(name, dir string) (*Index, error) {
	filename := filepath.Join(dir, fmt.Sprintf("%s.index.json", name))
	// Gosec ignored: filename is constructed from sanitized index name and internal dir.
	file, err := os.Open(filename) // #nosec G304
	if err != nil {
		if os.IsNotExist(err) {
			return NewIndex(name), nil
		}
		return nil, err
	}
	defer file.Close()

	var idx Index
	if err := json.NewDecoder(file).Decode(&idx); err != nil {
		return nil, err
	}
	idx.Name = name // Ensure name matches
	return &idx, nil
}

// --- Helpers ---

type tokenSpan struct {
	start int
	end   int
}

type tokenScratch struct {
	buf   []byte
	spans []tokenSpan
}

var tokenScratchPool = sync.Pool{
	New: func() any {
		return &tokenScratch{
			buf:   make([]byte, 0, 256),
			spans: make([]tokenSpan, 0, 64),
		}
	},
}

// tokenize performs a zero-regex single-pass ASCII alphanumeric tokenization
// with lowercasing, packing all token bytes into a single backing string to
// minimize heap allocations.
func tokenize(text string) []string {
	if len(text) == 0 {
		return nil
	}

	sc := tokenScratchPool.Get().(*tokenScratch)
	buf := sc.buf[:0]
	spans := sc.spans[:0]

	inToken := false
	tokStart := 0

	for i := 0; i < len(text); i++ {
		c := text[i]
		isLower := c >= 'a' && c <= 'z'
		isUpper := c >= 'A' && c <= 'Z'
		isDigit := c >= '0' && c <= '9'

		if isLower || isUpper || isDigit {
			if !inToken {
				tokStart = len(buf)
				inToken = true
			}
			if isUpper {
				c += 'a' - 'A'
			}
			buf = append(buf, c)
		} else if inToken {
			spans = append(spans, tokenSpan{start: tokStart, end: len(buf)})
			inToken = false
		}
	}
	if inToken {
		spans = append(spans, tokenSpan{start: tokStart, end: len(buf)})
	}

	var tokens []string
	if len(spans) > 0 {
		packed := string(buf)
		tokens = make([]string, len(spans))
		for i, sp := range spans {
			tokens[i] = packed[sp.start:sp.end]
		}
	}

	// Retain reasonably sized buffers in the pool to keep memory footprint <10MB.
	if cap(buf) <= 64*1024 {
		sc.buf = buf[:0]
	} else {
		sc.buf = make([]byte, 0, 256)
	}
	if cap(spans) <= 4096 {
		sc.spans = spans[:0]
	} else {
		sc.spans = make([]tokenSpan, 0, 64)
	}
	tokenScratchPool.Put(sc)

	return tokens
}

func chunkText(text string, size, overlap int) []string {
	if len(text) <= size {
		return []string{text}
	}

	var chunks []string
	runes := []rune(text)

	for i := 0; i < len(runes); i += (size - overlap) {
		end := i + size
		if end > len(runes) {
			end = len(runes)
		}
		chunks = append(chunks, string(runes[i:end]))
		if end >= len(runes) {
			break
		}
	}
	return chunks
}
