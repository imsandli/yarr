// Package ranker learns from thumb ratings which items are of interest.
//
// Every unread item is embedded (title and the beginning of the text) by an embedding
// model, a small logistic regression is trained on the rated items, and each unread item
// gets a score between 0 and 1. The server hands the score to the frontend, which dims
// the items with a low one.
package ranker

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/nkanaev/yarr/src/content/htmlutil"
	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

const (
	// MinRatings is how many thumbs up and how many thumbs down it takes before items
	// are scored at all.
	MinRatings = 5

	embedBatch    = 16
	embedTextSize = 1000 // runes; more text makes embedding slower, not much better
	rescoreEvery  = 20   // batches, so a long backlog shows scores as it goes
	idleInterval  = 5 * time.Minute
	cvFolds       = 5
	cvMinSamples  = 30
	cvMaxSamples  = 3000
)

type Status struct {
	model.RankStats
	Enabled bool `json:"enabled"`
	// Trained is false until there are MinRatings thumbs each way.
	Trained    bool      `json:"trained"`
	MinRatings int       `json:"min_ratings"`
	Accuracy   float64   `json:"accuracy,omitempty"`
	TrainedAt  time.Time `json:"trained_at,omitzero"`
	LastError  string    `json:"last_error,omitempty"`
}

type Ranker struct {
	db       storage.RankStore
	embedder Embedder
	model    string
	kick     chan struct{}

	mu     sync.Mutex
	status Status
}

func New(db storage.RankStore, embedder Embedder, embedModel string) *Ranker {
	return &Ranker{
		db:       db,
		embedder: embedder,
		model:    embedModel,
		kick:     make(chan struct{}, 1),
		status:   Status{Enabled: true, MinRatings: MinRatings},
	}
}

// Kick makes the ranker look for work now, e.g. after a rating.
func (r *Ranker) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

func (r *Ranker) Status() any {
	r.mu.Lock()
	status := r.status
	r.mu.Unlock()
	status.RankStats = r.db.RankStats(r.model)
	return status
}

func (r *Ranker) Start() {
	go func() {
		retrain := true
		for {
			if r.Run(context.Background(), retrain) {
				retrain = false
			}
			select {
			case <-r.kick:
				retrain = true
			case <-time.After(idleInterval):
			}
		}
	}()
}

func itemText(item model.ItemText) string {
	text := item.Title + "\n\n" + htmlutil.ExtractText(item.Content)
	return htmlutil.TruncateText(text, embedTextSize)
}

// Run embeds what is missing and, if anything changed or retrain is set, trains and
// scores. It reports whether it got through without an error.
func (r *Ranker) Run(ctx context.Context, retrain bool) bool {
	r.db.PruneRank()

	batches := 0
	for {
		items := r.db.ItemsToEmbed(r.model, embedBatch)
		if len(items) == 0 {
			break
		}
		texts := make([]string, len(items))
		for i, item := range items {
			texts[i] = itemText(item)
		}
		vectors, err := r.embedder.Embed(ctx, texts)
		if err != nil {
			r.setError(err)
			return false
		}
		embeddings := make([]model.ItemEmbedding, len(items))
		for i, item := range items {
			embeddings[i] = model.ItemEmbedding{ItemID: item.ItemID, FeedID: item.FeedID, Vector: vectors[i]}
		}
		if !r.db.SaveEmbeddings(r.model, embeddings) {
			return false
		}
		retrain = true
		batches++
		if batches%rescoreEvery == 0 {
			r.trainAndScore()
		}
	}
	if batches > 0 {
		log.Printf("ranker: embedded %d batches of items", batches)
	}
	if retrain {
		r.trainAndScore()
	}
	r.setError(nil)
	return true
}

func (r *Ranker) setError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if msg != "" && msg != r.status.LastError {
		log.Printf("ranker: %s", msg)
	}
	r.status.LastError = msg
}

func (r *Ranker) trainAndScore() {
	rows := r.db.RankTrainingSet(r.model)
	samples := make([]Sample, 0, len(rows))
	up, down := 0, 0
	dim := 0
	for _, row := range rows {
		if dim == 0 {
			dim = len(row.Vector)
		}
		if len(row.Vector) != dim || dim == 0 {
			continue
		}
		if row.Label > 0 {
			up++
		} else {
			down++
		}
		samples = append(samples, Sample{FeedID: row.FeedID, Vector: row.Vector, Label: row.Label})
	}

	if up < MinRatings || down < MinRatings {
		r.db.ClearScores()
		r.mu.Lock()
		r.status.Trained = false
		r.status.Accuracy = 0
		r.mu.Unlock()
		return
	}

	m := Train(samples)
	accuracy := 0.0
	if len(samples) >= cvMinSamples && len(samples) <= cvMaxSamples {
		accuracy = CrossValidate(samples, cvFolds)
	}

	scores := make(map[int64]float64)
	for _, row := range r.db.RankScoringSet(r.model) {
		if len(row.Vector) == dim {
			scores[row.ItemID] = m.Score(row.FeedID, row.Vector)
		}
	}
	r.db.SaveScores(scores)

	r.mu.Lock()
	r.status.Trained = true
	r.status.Accuracy = accuracy
	r.status.TrainedAt = time.Now()
	r.mu.Unlock()
	quality := "too few ratings to estimate the accuracy"
	if accuracy > 0 {
		quality = fmt.Sprintf("accuracy %.2f", accuracy)
	}
	log.Printf("ranker: trained on %d up / %d down (%s), scored %d unread items", up, down, quality, len(scores))
}
