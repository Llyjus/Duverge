package trade

import "math"

// One military character occupies one population, independent of cost and power.
func (b Bundle) RecoveryPrice() (int64, bool) {
	if !b.Valid(false) || b.Count != 0 || b.Resources[0] != 0 {
		return 0, false
	}
	total := int64(len(b.Military)) * 10
	for j, rate := range [...]int64{0, 5, 10, 100, 200, 400, 500} {
		if rate == 0 {
			continue
		}
		if b.Resources[j] > (math.MaxInt64-total)/rate {
			return 0, false
		}
		total += rate * b.Resources[j]
	}
	return total, total > 0
}
