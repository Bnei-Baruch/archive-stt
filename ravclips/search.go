package ravclips

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Types: the content types a clip's source is looked for in
var Types = []string{"LESSON_PART", "VIDEO_PROGRAM_CHAPTER", "CLIP"}

const (
	// PhraseWords heard words in a row are one phrase, a phrase every PhraseStep words, matched with PhraseSlop
	PhraseWords = 6
	PhraseStep  = 3
	PhraseSlop  = 2
	// MinPhrases: a lesson with fewer of a window's phrases is chance (one phrase matches anywhere)
	MinPhrases = 2
)

// Elastic: the archive's search index of one language (archive-backend's prod_results_he; staging's copy is kept
// current by its events), read only: a window's phrases, the unit with the most of them
type Elastic struct {
	URL   string // http://host:9200
	Index string // prod_results_he
	HTTP  *http.Client
	Pause time.Duration // between queries: the staging host is small
}

var nonWord = regexp.MustCompile(`[^\p{L}\p{N}_]+`)

// phrases: the words without punctuation, PhraseWords in a row every PhraseStep, the last one to the end
func phrases(words []string) []string {
	var ws []string
	for _, w := range words {
		if w = nonWord.ReplaceAllString(w, ""); w != "" {
			ws = append(ws, w)
		}
	}
	var out []string
	for i := 0; i < len(ws); i += PhraseStep {
		if i+PhraseWords >= len(ws) { // the last: to the end, as long as the others
			out = append(out, strings.Join(ws[max(0, len(ws)-PhraseWords):], " "))
			break
		}
		out = append(out, strings.Join(ws[i:i+PhraseWords], " "))
	}
	return out
}

// Top is the unit (of Types, before the date) with the most of the words' phrases and how many; "" if none has
// MinPhrases
func (e *Elastic) Top(ctx context.Context, words []string, before string) (string, int, error) {
	var should []interface{}
	for _, p := range phrases(words) {
		should = append(should, map[string]interface{}{"constant_score": map[string]interface{}{"filter": map[string]interface{}{
			"match_phrase": map[string]interface{}{"content": map[string]interface{}{"query": p, "slop": PhraseSlop}}}}})
	}
	types := make([]string, len(Types))
	for i, t := range Types {
		types[i] = "content_type:" + t
	}
	q := map[string]interface{}{
		"size": 1, "_source": []string{"mdb_uid"},
		"query": map[string]interface{}{"bool": map[string]interface{}{
			"should": should, "minimum_should_match": 1,
			"filter": []interface{}{
				map[string]interface{}{"term": map[string]interface{}{"result_type": "units"}},
				map[string]interface{}{"range": map[string]interface{}{"effective_date": map[string]interface{}{"lt": before}}},
				map[string]interface{}{"terms": map[string]interface{}{"filter_values": types}},
			}}},
	}
	var out struct {
		Hits struct {
			Hits []struct {
				Score  float64 `json:"_score"`
				Source struct {
					UID string `json:"mdb_uid"`
				} `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if e.Pause > 0 {
		select {
		case <-time.After(e.Pause):
		case <-ctx.Done():
			return "", 0, ctx.Err()
		}
	}
	if err := postJSON(ctx, e.HTTP, strings.TrimRight(e.URL, "/")+"/"+e.Index+"/_search", nil, q, &out); err != nil {
		return "", 0, fmt.Errorf("elastic: %w", err)
	}
	if len(out.Hits.Hits) == 0 || int(out.Hits.Hits[0].Score) < MinPhrases {
		return "", 0, nil
	}
	return out.Hits.Hits[0].Source.UID, int(out.Hits.Hits[0].Score), nil
}

// Poster posts JSON to ai-trns (aitrns.Client.Post): its proxies of the embeddings service and Qdrant
type Poster interface {
	Post(path string, body []byte) ([]byte, error)
}

// Vectors: the archive's chunks in Qdrant (bge-m3, archive-backend's semantic search) through ai-trns: the unit of
// the chunk nearest to a window's text
type Vectors struct {
	AiTrns     Poster
	Model      string // bge-m3
	Collection string // archive_chunks
}

// Embed is the texts' vectors
func (v *Vectors) Embed(texts []string) ([][]float32, error) {
	body, _ := json.Marshal(map[string]interface{}{"model": v.Model, "input": texts})
	b, err := v.AiTrns.Post("/v1/embeddings", body)
	if err != nil {
		return nil, fmt.Errorf("embeddings: %w", err)
	}
	var out struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &out); err != nil || len(out.Data) != len(texts) {
		return nil, fmt.Errorf("embeddings: %d of %d (%v)", len(out.Data), len(texts), err)
	}
	vs := make([][]float32, len(texts))
	for i, d := range out.Data {
		vs[i] = d.Embedding
	}
	return vs, nil
}

// Top is the unit (Hebrew, of Types, before the date) of the chunk nearest to vec, and its score
func (v *Vectors) Top(vec []float32, before string) (string, float64, error) {
	q := map[string]interface{}{
		"query": vec, "group_by": "unit_uid", "limit": 1, "group_size": 1, "with_payload": []string{"unit_uid"},
		"filter": map[string]interface{}{"must": []interface{}{
			map[string]interface{}{"key": "language", "match": map[string]interface{}{"value": Language}},
			map[string]interface{}{"key": "content_type", "match": map[string]interface{}{"any": Types}},
			map[string]interface{}{"key": "date", "range": map[string]interface{}{"lt": before + "T00:00:00Z"}},
		}},
		"params": map[string]interface{}{"quantization": map[string]interface{}{"rescore": true, "oversampling": 2.0}},
	}
	body, _ := json.Marshal(q)
	b, err := v.AiTrns.Post("/qdrant/collections/"+v.Collection+"/points/query/groups", body)
	if err != nil {
		return "", 0, fmt.Errorf("qdrant: %w", err)
	}
	var out struct {
		Result struct {
			Groups []struct {
				ID   interface{} `json:"id"`
				Hits []struct {
					Score float64 `json:"score"`
				} `json:"hits"`
			} `json:"groups"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return "", 0, fmt.Errorf("qdrant: %w", err)
	}
	if len(out.Result.Groups) == 0 || len(out.Result.Groups[0].Hits) == 0 {
		return "", 0, nil
	}
	g := out.Result.Groups[0]
	return fmt.Sprint(g.ID), g.Hits[0].Score, nil
}

func postJSON(ctx context.Context, c *http.Client, url string, headers map[string]string, body, out interface{}) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	rb, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		text := string(rb)
		if len(text) > 200 {
			text = text[:200]
		}
		return fmt.Errorf("%d %s", res.StatusCode, text)
	}
	return json.Unmarshal(rb, out)
}
