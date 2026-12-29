package sqlite

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/nkanaev/yarr/src/storage/model"
)

// The ranking table lives outside the numbered migrations on purpose: it belongs to this
// fork, and a migration of its own would take the number of the next upstream one.
//
// No foreign key to items: a rating and its embedding must outlive the item, which is
// deleted once it is old (see DeleteOldItems), or the model would forget what it learned.
const rankSchema = `
	create table if not exists item_ml (
		item_id   integer primary key,
		feed_id   integer not null,
		rating    integer,
		rated_at  datetime,
		opened    integer not null default 0,
		embedding blob,
		model     text,
		score     real
	);
	create index if not exists idx_item_ml_rating on item_ml(rating) where rating is not null;
`

func ensureRankSchema(db *sql.DB) error {
	_, err := db.Exec(rankSchema)
	return err
}

func encodeVector(v []float32) []byte {
	buf := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(x))
	}
	return buf
}

func decodeVector(buf []byte) []float32 {
	v := make([]float32, len(buf)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[4*i:]))
	}
	return v
}

func (s *SQLiteStorage) SetItemRating(itemID int64, rating int) bool {
	var value any
	switch {
	case rating > 0:
		value = 1
	case rating < 0:
		value = -1
	}
	_, err := s.db.Exec(`
		insert into item_ml (item_id, feed_id, rating, rated_at)
		select id, feed_id, :rating, :now from items where id = :id
		on conflict (item_id) do update set rating = excluded.rating, rated_at = excluded.rated_at
	`, sql.Named("rating", value), sql.Named("now", time.Now().UTC()), sql.Named("id", itemID))
	if err != nil {
		log.Print(err)
	}
	return err == nil
}

func (s *SQLiteStorage) SetItemOpened(itemID int64) bool {
	_, err := s.db.Exec(`
		insert into item_ml (item_id, feed_id, opened)
		select id, feed_id, 1 from items where id = :id
		on conflict (item_id) do update set opened = 1
	`, sql.Named("id", itemID))
	if err != nil {
		log.Print(err)
	}
	return err == nil
}

func (s *SQLiteStorage) ItemMarks(itemIDs []int64) map[int64]model.ItemMark {
	result := make(map[int64]model.ItemMark)
	if len(itemIDs) == 0 {
		return result
	}
	args := make([]any, len(itemIDs))
	for i, id := range itemIDs {
		args[i] = id
	}
	query := fmt.Sprintf(
		`select item_id, coalesce(rating, 0), score from item_ml where item_id in (%s)`,
		strings.TrimSuffix(strings.Repeat("?,", len(itemIDs)), ","),
	)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		log.Print(err)
		return result
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var mark model.ItemMark
		var score sql.NullFloat64
		if err := rows.Scan(&id, &mark.Rating, &score); err != nil {
			log.Print(err)
			return result
		}
		if score.Valid {
			mark.Score = &score.Float64
		}
		result[id] = mark
	}
	return result
}

// what the ranker cares about: rated, starred and unread items
const rankWanted = `(m.rating is not null or i.status in (0, 2))`

func (s *SQLiteStorage) ItemsToEmbed(embedModel string, limit int) []model.ItemText {
	result := make([]model.ItemText, 0)
	rows, err := s.db.Query(`
		select id, feed_id, title, content
		from items
		where id in (
			-- pick the ids first, so the sort does not drag the contents along
			select i.id
			from items i
			left join item_ml m on m.item_id = i.id
			where `+rankWanted+`
			  and (m.embedding is null or m.model is not :model)
			order by (m.rating is not null) desc, i.status desc, i.date desc, i.id desc
			limit :limit
		)
	`, sql.Named("model", embedModel), sql.Named("limit", limit))
	if err != nil {
		log.Print(err)
		return result
	}
	defer rows.Close()
	for rows.Next() {
		var x model.ItemText
		if err := rows.Scan(&x.ItemID, &x.FeedID, &x.Title, &x.Content); err != nil {
			log.Print(err)
			return result
		}
		result = append(result, x)
	}
	return result
}

func (s *SQLiteStorage) SaveEmbeddings(embedModel string, embeddings []model.ItemEmbedding) bool {
	tx, err := s.db.Begin()
	if err != nil {
		log.Print(err)
		return false
	}
	defer tx.Rollback()
	for _, e := range embeddings {
		_, err := tx.Exec(`
			insert into item_ml (item_id, feed_id, embedding, model)
			values (:id, :feed_id, :embedding, :model)
			on conflict (item_id) do update
			set embedding = excluded.embedding, model = excluded.model, score = null
		`,
			sql.Named("id", e.ItemID), sql.Named("feed_id", e.FeedID),
			sql.Named("embedding", encodeVector(e.Vector)), sql.Named("model", embedModel),
		)
		if err != nil {
			log.Print(err)
			return false
		}
	}
	if err := tx.Commit(); err != nil {
		log.Print(err)
		return false
	}
	return true
}

func (s *SQLiteStorage) rankSamples(query string, embedModel string) []model.RankSample {
	result := make([]model.RankSample, 0)
	rows, err := s.db.Query(query, sql.Named("model", embedModel))
	if err != nil {
		log.Print(err)
		return result
	}
	defer rows.Close()
	for rows.Next() {
		var x model.RankSample
		var vector []byte
		if err := rows.Scan(&x.ItemID, &x.FeedID, &vector, &x.Label); err != nil {
			log.Print(err)
			return result
		}
		x.Vector = decodeVector(vector)
		result = append(result, x)
	}
	return result
}

func (s *SQLiteStorage) RankTrainingSet(embedModel string) []model.RankSample {
	// a thumb wins over a star; the item itself may be gone already
	return s.rankSamples(fmt.Sprintf(`
		select m.item_id, m.feed_id, m.embedding, coalesce(m.rating, 1)
		from item_ml m
		left join items i on i.id = m.item_id
		where m.embedding is not null and m.model = :model
		  and (m.rating is not null or i.status = %d)
		order by m.item_id
	`, model.STARRED), embedModel)
}

func (s *SQLiteStorage) RankScoringSet(embedModel string) []model.RankSample {
	return s.rankSamples(fmt.Sprintf(`
		select m.item_id, m.feed_id, m.embedding, 0
		from item_ml m
		join items i on i.id = m.item_id
		where m.embedding is not null and m.model = :model and i.status = %d
	`, model.UNREAD), embedModel)
}

func (s *SQLiteStorage) SaveScores(scores map[int64]float64) bool {
	tx, err := s.db.Begin()
	if err != nil {
		log.Print(err)
		return false
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`update item_ml set score = ? where item_id = ?`)
	if err != nil {
		log.Print(err)
		return false
	}
	defer stmt.Close()
	for id, score := range scores {
		if _, err := stmt.Exec(score, id); err != nil {
			log.Print(err)
			return false
		}
	}
	if err := tx.Commit(); err != nil {
		log.Print(err)
		return false
	}
	return true
}

func (s *SQLiteStorage) ClearScores() bool {
	_, err := s.db.Exec(`update item_ml set score = null where score is not null`)
	if err != nil {
		log.Print(err)
	}
	return err == nil
}

func (s *SQLiteStorage) PruneRank() bool {
	_, err := s.db.Exec(`
		delete from item_ml
		where rating is null and item_id not in (select id from items)
	`)
	if err != nil {
		log.Print(err)
	}
	return err == nil
}

func (s *SQLiteStorage) RankStats(embedModel string) model.RankStats {
	var stats model.RankStats
	err := s.db.QueryRow(`
		select
			coalesce(sum(rating = 1), 0),
			coalesce(sum(rating = -1), 0),
			coalesce(sum(embedding is not null and model = :model), 0),
			coalesce(sum(score is not null), 0)
		from item_ml
	`, sql.Named("model", embedModel)).Scan(&stats.Up, &stats.Down, &stats.Embedded, &stats.Scored)
	if err != nil {
		log.Print(err)
	}
	err = s.db.QueryRow(`
		select count(*)
		from items i
		left join item_ml m on m.item_id = i.id
		where `+rankWanted+` and (m.embedding is null or m.model is not :model)
	`, sql.Named("model", embedModel)).Scan(&stats.Pending)
	if err != nil {
		log.Print(err)
	}
	return stats
}
