package model

// ItemMark is what the ranker knows about an item.
type ItemMark struct {
	Rating int      // 1 thumb up, -1 thumb down, 0 not rated
	Score  *float64 // probability that the item is of interest, nil when not scored
}

// ItemText is the part of an item that gets embedded.
type ItemText struct {
	ItemID  int64
	FeedID  int64
	Title   string
	Content string
}

type ItemEmbedding struct {
	ItemID int64
	FeedID int64
	Vector []float32
}

// RankSample is an embedded item, with a label when it is used for training.
type RankSample struct {
	ItemID int64
	FeedID int64
	Vector []float32
	Label  int // 1 or -1; 0 when unlabelled
}

type RankStats struct {
	Up       int `json:"up"`
	Down     int `json:"down"`
	Embedded int `json:"embedded"`
	Pending  int `json:"pending"`
	Scored   int `json:"scored"`
}
