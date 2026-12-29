package ranker

import (
	"math/rand"
	"testing"
)

// two noisy clusters, plus a feed that is liked whatever it writes about
func testSamples(n int, rng *rand.Rand) []Sample {
	const dim = 32
	samples := make([]Sample, 0, n)
	for i := range n {
		label := 1
		if i%2 == 0 {
			label = -1
		}
		v := make([]float32, dim)
		for j := range v {
			v[j] = float32(rng.NormFloat64()) * 0.5
		}
		v[0] += float32(label)
		v[1] -= float32(label) * 0.5
		samples = append(samples, Sample{FeedID: int64(i % 4), Vector: v, Label: label})
	}
	return samples
}

func TestTrainSeparatesClusters(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	m := Train(testSamples(200, rng))

	hits := 0
	test := testSamples(200, rng)
	for _, s := range test {
		if (m.Score(s.FeedID, s.Vector) >= 0.5) == (s.Label > 0) {
			hits++
		}
	}
	if hits < 180 {
		t.Fatalf("expected at least 180 of 200 right, got %d", hits)
	}
	if acc := CrossValidate(test, 5); acc < 0.85 {
		t.Fatalf("expected a cross-validated accuracy of at least 0.85, got %.2f", acc)
	}
}

func TestTrainUnbalanced(t *testing.T) {
	// many more thumbs down than up must not make everything a thumb down
	rng := rand.New(rand.NewSource(7))
	all := testSamples(400, rng)
	samples := make([]Sample, 0)
	ups := 0
	for _, s := range all {
		if s.Label > 0 {
			if ups >= 15 {
				continue
			}
			ups++
		}
		samples = append(samples, s)
	}
	m := Train(samples)

	liked, total := 0, 0
	for _, s := range testSamples(200, rng) {
		if s.Label > 0 {
			total++
			if m.Score(s.FeedID, s.Vector) >= 0.5 {
				liked++
			}
		}
	}
	if liked < total*8/10 {
		t.Fatalf("expected at least 80%% of the liked items to score high, got %d of %d", liked, total)
	}
}

func TestFeedBias(t *testing.T) {
	// same content everywhere; only the feed tells the classes apart
	rng := rand.New(rand.NewSource(3))
	samples := make([]Sample, 0)
	for i := range 60 {
		v := make([]float32, 16)
		for j := range v {
			v[j] = float32(rng.NormFloat64())
		}
		label, feed := 1, int64(1)
		if i%2 == 0 {
			label, feed = -1, 2
		}
		samples = append(samples, Sample{FeedID: feed, Vector: v, Label: label})
	}
	m := Train(samples)
	v := make([]float32, 16)
	if up, down := m.Score(1, v), m.Score(2, v); up <= down {
		t.Fatalf("expected the liked feed to score higher: %.2f vs %.2f", up, down)
	}
}
