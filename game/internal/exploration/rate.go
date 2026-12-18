package exploration

import (
	"math"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"
)

const FamineSource = "famine"

func validMultiplier(source string, percent int) bool {
	return percent > 0 && strings.TrimSpace(source) != "" && utf8.ValidString(source)
}

// SetMultiplier replaces one independent speed factor. 100 is neutral.
func (s *State) SetMultiplier(source string, percent int) error {
	if !validMultiplier(source, percent) {
		return ErrInvalid
	}
	if s.Multipliers == nil {
		s.Multipliers = make(map[string]int)
	}
	s.Multipliers[source] = percent
	return nil
}
func (s *State) RemoveMultiplier(source string) { delete(s.Multipliers, source) }

// Duration truncates only the final quotient, reserving zero for idle workers.
func (s State) Duration(pop int) time.Duration {
	if pop <= 0 {
		return 0
	}
	if len(s.Multipliers) == 0 {
		return time.Duration(max(1, uint64(20*time.Second)/(uint64(pop)+1)))
	}
	num := big.NewInt(int64(20 * time.Second))
	den := new(big.Int).SetUint64(uint64(pop) + 1)
	for _, percent := range s.Multipliers {
		if percent <= 0 {
			return 0
		}
		num.Mul(num, big.NewInt(100))
		den.Mul(den, big.NewInt(int64(percent)))
	}
	num.Quo(num, den)
	if !num.IsInt64() {
		return math.MaxInt64
	}
	return time.Duration(max(1, num.Int64()))
}

// Efficiency is a display value. Round once so map iteration order cannot affect it.
func (s State) Efficiency() float64 {
	if len(s.Multipliers) == 0 {
		return 1
	}
	rate := big.NewRat(1, 1)
	for _, percent := range s.Multipliers {
		rate.Mul(rate, big.NewRat(int64(percent), 100))
	}
	v, _ := rate.Float64()
	return min(v, math.MaxFloat64)
}
