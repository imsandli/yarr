package storage

import "github.com/nkanaev/yarr/src/storage/model"

// RankStore keeps thumb ratings, embeddings and scores for items.
// It is optional: a Storage that does not implement it has no ranking.
type RankStore interface {
	// SetItemRating stores a thumb up (1) or down (-1); 0 removes the rating.
	SetItemRating(itemID int64, rating int) bool
	// SetItemOpened records that the item was opened, not just swept away.
	SetItemOpened(itemID int64) bool
	ItemMarks(itemIDs []int64) map[int64]model.ItemMark

	// ItemsToEmbed lists rated, starred and unread items without an embedding of the model.
	ItemsToEmbed(embedModel string, limit int) []model.ItemText
	SaveEmbeddings(embedModel string, embeddings []model.ItemEmbedding) bool
	// RankTrainingSet lists the embedded items that are rated or starred.
	RankTrainingSet(embedModel string) []model.RankSample
	// RankScoringSet lists the embedded unread items.
	RankScoringSet(embedModel string) []model.RankSample
	SaveScores(scores map[int64]float64) bool
	ClearScores() bool
	// PruneRank drops what is left of unrated items that no longer exist.
	PruneRank() bool
	RankStats(embedModel string) model.RankStats
}
