package ranker

import (
	"math"
	"math/rand"
)

// Sample is one embedded item; Label is 1 (liked) or -1 (disliked).
type Sample struct {
	FeedID int64
	Vector []float32
	Label  int
}

// Model is a logistic regression over the embedding plus one bias per feed.
type Model struct {
	mean     []float64
	scale    float64
	weights  []float64
	bias     float64
	feedBias map[int64]float64
}

const (
	trainEpochs   = 300
	trainRate     = 0.5
	weightDecay   = 0.01 // on the embedding weights
	feedBiasDecay = 0.05 // stronger: one thumb must not condemn a whole feed
)

func sigmoid(z float64) float64 {
	return 1 / (1 + math.Exp(-z))
}

// features centers the vector on the training mean and scales it to about unit variance.
func (m *Model) features(v []float32, out []float64) {
	for i := range out {
		out[i] = (float64(v[i]) - m.mean[i]) * m.scale
	}
}

// Train fits a model. Classes are weighted so that both count the same, however many
// thumbs up and down there are.
func Train(samples []Sample) *Model {
	if len(samples) == 0 {
		return nil
	}
	dim := len(samples[0].Vector)
	n := len(samples)

	m := &Model{
		mean:     make([]float64, dim),
		weights:  make([]float64, dim),
		feedBias: make(map[int64]float64),
	}
	for _, s := range samples {
		for i, x := range s.Vector {
			m.mean[i] += float64(x)
		}
	}
	for i := range m.mean {
		m.mean[i] /= float64(n)
	}
	variance := 0.0
	for _, s := range samples {
		for i, x := range s.Vector {
			d := float64(x) - m.mean[i]
			variance += d * d
		}
	}
	variance /= float64(n * dim)
	m.scale = 1
	if variance > 0 {
		// the whole vector gets a length of about 1, each feature a variance of 1/dim
		m.scale = 1 / math.Sqrt(variance*float64(dim))
	}

	xs := make([][]float64, n)
	ys := make([]float64, n)
	cw := make([]float64, n)
	pos, neg := 0, 0
	for _, s := range samples {
		if s.Label > 0 {
			pos++
		} else {
			neg++
		}
	}
	for i, s := range samples {
		xs[i] = make([]float64, dim)
		m.features(s.Vector, xs[i])
		if s.Label > 0 {
			ys[i] = 1
			cw[i] = 0.5 / float64(max(pos, 1))
		} else {
			cw[i] = 0.5 / float64(max(neg, 1))
		}
	}

	grad := make([]float64, dim)
	feedGrad := make(map[int64]float64)
	for range trainEpochs {
		for i := range grad {
			grad[i] = 0
		}
		clear(feedGrad)
		biasGrad := 0.0
		for i, x := range xs {
			z := m.bias + m.feedBias[samples[i].FeedID]
			for j, w := range m.weights {
				z += w * x[j]
			}
			g := (sigmoid(z) - ys[i]) * cw[i]
			for j := range grad {
				grad[j] += g * x[j]
			}
			biasGrad += g
			feedGrad[samples[i].FeedID] += g
		}
		for j := range m.weights {
			m.weights[j] -= trainRate * (grad[j] + weightDecay*m.weights[j])
		}
		m.bias -= trainRate * biasGrad
		for feed, g := range feedGrad {
			m.feedBias[feed] -= trainRate * (g + feedBiasDecay*m.feedBias[feed])
		}
	}
	return m
}

// Score is the probability that the item is of interest.
func (m *Model) Score(feedID int64, vector []float32) float64 {
	z := m.bias + m.feedBias[feedID]
	for i, w := range m.weights {
		z += w * (float64(vector[i]) - m.mean[i]) * m.scale
	}
	return sigmoid(z)
}

// CrossValidate estimates how often the model is right on items it has not seen, as the
// mean of the hit rates for liked and for disliked items (0.5 is guessing).
func CrossValidate(samples []Sample, folds int) float64 {
	shuffled := make([]Sample, len(samples))
	copy(shuffled, samples)
	rng := rand.New(rand.NewSource(1))
	rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })

	var hitPos, hitNeg, numPos, numNeg float64
	for fold := range folds {
		train := make([]Sample, 0, len(shuffled))
		test := make([]Sample, 0, len(shuffled)/folds+1)
		for i, s := range shuffled {
			if i%folds == fold {
				test = append(test, s)
			} else {
				train = append(train, s)
			}
		}
		m := Train(train)
		if m == nil {
			continue
		}
		for _, s := range test {
			liked := m.Score(s.FeedID, s.Vector) >= 0.5
			if s.Label > 0 {
				numPos++
				if liked {
					hitPos++
				}
			} else {
				numNeg++
				if !liked {
					hitNeg++
				}
			}
		}
	}
	if numPos == 0 || numNeg == 0 {
		return 0
	}
	return (hitPos/numPos + hitNeg/numNeg) / 2
}
