package missed_pgcr

// FindCutoff returns the largest id in [lo, hi] for which isOld holds, assuming isOld is true up to some id
// and false after it. It returns 0 when no id in the range is old.
func FindCutoff(lo, hi int64, isOld func(id int64) (bool, error)) (int64, error) {
	old, err := isOld(lo)
	if err != nil || !old {
		return 0, err
	}
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		old, err := isOld(mid)
		if err != nil {
			return 0, err
		}
		if old {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo, nil
}
