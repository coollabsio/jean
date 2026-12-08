package platform

func nofileTarget(max uint64) uint64 { return max }

func nofileFallback(uint64, uint64) (uint64, bool) { return 0, false }
