package cacheaudit

import "math/rand"

// newRand 建固定种子随机源。
func newRand(seed int64) *rand.Rand { return rand.New(rand.NewSource(seed)) }
