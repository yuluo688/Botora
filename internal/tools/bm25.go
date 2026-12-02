package tools

import (
	"math"
	"strings"
	"unicode"
)

// Document represents an indexed searchable item for hybrid CJK/ASCII BM25 scoring.
type Document struct {
	ID   string
	Text string
}

type scoredDoc struct {
	ID    string
	Score float64
}

type bm25Index struct {
	k1    float64
	b     float64
	docs  []docTerms
	idf   map[string]float64
	avgDL float64
}

type docTerms struct {
	id     string
	tf     map[string]int
	length int
}

func newBM25Index(docs []Document) *bm25Index {
	idx := &bm25Index{
		k1:  1.2,
		b:   0.75,
		idf: make(map[string]float64),
	}
	df := make(map[string]int)
	totalLen := 0
	idx.docs = make([]docTerms, 0, len(docs))

	for _, d := range docs {
		tokens := tokenizeMixedText(d.Text)
		tf := make(map[string]int, len(tokens))
		seen := make(map[string]struct{}, len(tokens))
		for _, tok := range tokens {
			tf[tok]++
			if _, ok := seen[tok]; !ok {
				seen[tok] = struct{}{}
				df[tok]++
			}
		}
		totalLen += len(tokens)
		idx.docs = append(idx.docs, docTerms{
			id:     d.ID,
			tf:     tf,
			length: len(tokens),
		})
	}
	n := float64(len(docs))
	if n > 0 {
		idx.avgDL = float64(totalLen) / n
	}
	if idx.avgDL <= 0 {
		idx.avgDL = 1
	}
	for term, freq := range df {
		idx.idf[term] = math.Log((n-float64(freq)+0.5)/(float64(freq)+0.5) + 1.0)
	}
	return idx
}

func (idx *bm25Index) search(query string, limit int) []scoredDoc {
	if idx == nil || len(idx.docs) == 0 {
		return nil
	}
	qTokens := tokenizeMixedText(query)
	if len(qTokens) == 0 {
		return nil
	}
	out := make([]scoredDoc, 0, len(idx.docs))
	for _, doc := range idx.docs {
		score := 0.0
		for _, qt := range qTokens {
			tf := doc.tf[qt]
			if tf == 0 {
				continue
			}
			idf := idx.idf[qt]
			num := float64(tf) * (idx.k1 + 1.0)
			den := float64(tf) + idx.k1*(1.0-idx.b+idx.b*float64(doc.length)/idx.avgDL)
			score += idf * (num / den)
		}
		if score > 0 {
			out = append(out, scoredDoc{ID: doc.id, Score: score})
		}
	}
	sortScoredDocs(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func sortScoredDocs(items []scoredDoc) {
	for i := 1; i < len(items); i++ {
		cur := items[i]
		j := i - 1
		for j >= 0 && (items[j].Score < cur.Score || (items[j].Score == cur.Score && items[j].ID > cur.ID)) {
			items[j+1] = items[j]
			j--
		}
		items[j+1] = cur
	}
}

// tokenizeMixedText produces lowercased ASCII/number tokens plus Han bigrams
// (falling back to single Han unigrams only when isolated) so mixed CJK/ASCII searches stay sharp.
func tokenizeMixedText(input string) []string {
	var tokens []string
	var asciiBuf strings.Builder
	var cjkRun []rune

	flushASCII := func() {
		if asciiBuf.Len() == 0 {
			return
		}
		tokens = append(tokens, strings.ToLower(asciiBuf.String()))
		asciiBuf.Reset()
	}
	flushCJK := func() {
		if len(cjkRun) == 0 {
			return
		}
		if len(cjkRun) == 1 {
			tokens = append(tokens, string(cjkRun[0]))
		} else {
			for i := 0; i < len(cjkRun)-1; i++ {
				tokens = append(tokens, string([]rune{cjkRun[i], cjkRun[i+1]}))
			}
			// Also include bigrams weighted twice and keep unigrams lighter? Bigrams alone give crisp phrase match,
			// while adding boundary characters only if short keeps precision high without matching single unrelated chars.
			if len(cjkRun) <= 3 {
				for _, r := range cjkRun {
					tokens = append(tokens, string(r))
				}
			}
		}
		cjkRun = cjkRun[:0]
	}

	for _, r := range input {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			cjkRun = append(cjkRun, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			asciiBuf.WriteRune(unicode.ToLower(r))
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return tokens
}
