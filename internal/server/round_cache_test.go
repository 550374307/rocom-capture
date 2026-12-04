package server

import (
	"sync"
	"testing"
)

// TestRoundCacheBasic 验证缓存写入与读取。
func TestRoundCacheBasic(t *testing.T) {
	key := [32]byte{1, 2, 3}
	if _, ok := roundCacheGet(key); ok {
		t.Fatal("空缓存不应命中")
	}
	d := &RoundDetail{SeqNum: 1}
	roundCachePut(key, d)

	got, ok := roundCacheGet(key)
	if !ok {
		t.Fatal("写入后应命中")
	}
	if got != d {
		t.Fatalf("返回的指针不一致: %p vs %p", got, d)
	}
}

// TestRoundCacheNoOverwrite 同一 key 重复写入不覆盖（保持首次结果）。
func TestRoundCacheNoOverwrite(t *testing.T) {
	key := [32]byte{9}
	first := &RoundDetail{SeqNum: 1}
	second := &RoundDetail{SeqNum: 2}
	roundCachePut(key, first)
	roundCachePut(key, second)
	got, _ := roundCacheGet(key)
	if got != first {
		t.Fatalf("应保留首次写入，实际 %d", got.SeqNum)
	}
	// 且 order 不应重复追加（否则会提前把别人挤出去）
	if len(roundDecodeCache.order) > roundDecodeCache.cap {
		t.Fatalf("order 长度 %d 超过容量 %d", len(roundDecodeCache.order), roundDecodeCache.cap)
	}
}

// TestRoundCacheEviction 超过容量时按 FIFO 淘汰最旧的。
func TestRoundCacheEviction(t *testing.T) {
	// 清空，避免与其它用例互相影响
	roundDecodeCache.mu.Lock()
	roundDecodeCache.data = map[[32]byte]*RoundDetail{}
	roundDecodeCache.order = nil
	roundDecodeCache.cap = 4
	roundDecodeCache.mu.Unlock()
	defer func() {
		roundDecodeCache.mu.Lock()
		roundDecodeCache.data = map[[32]byte]*RoundDetail{}
		roundDecodeCache.order = nil
		roundDecodeCache.cap = 256
		roundDecodeCache.mu.Unlock()
	}()

	for i := 0; i < 4; i++ {
		k := [32]byte{byte(i)}
		roundCachePut(k, &RoundDetail{SeqNum: 1})
	}
	// 再插一个 -> 最旧的 [0] 应被淘汰
	roundCachePut([32]byte{99}, &RoundDetail{SeqNum: 99})

	if _, ok := roundCacheGet([32]byte{0}); ok {
		t.Fatal("最旧的 key 应已被淘汰")
	}
	if _, ok := roundCacheGet([32]byte{99}); !ok {
		t.Fatal("新 key 应存在")
	}
	if len(roundDecodeCache.order) != 4 {
		t.Fatalf("order 长度应保持容量 4，实际 %d", len(roundDecodeCache.order))
	}
}

// TestRoundCacheConcurrent 并发读写不 panic（配合 -race 检查）。
func TestRoundCacheConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func(n int) {
			defer wg.Done()
			roundCachePut([32]byte{byte(n)}, &RoundDetail{SeqNum: 7})
		}(i)
		go func(n int) {
			defer wg.Done()
			roundCacheGet([32]byte{byte(n)})
		}(i)
	}
	wg.Wait()
}

// TestDecodeRoundEmpty 空 raw 直接返回 nil，不进缓存也不崩溃（负向）。
func TestDecodeRoundEmpty(t *testing.T) {
	if d := decodeRound(nil); d != nil {
		t.Fatal("nil raw 应返回 nil")
	}
	if d := decodeRound([]byte{}); d != nil {
		t.Fatal("空 raw 应返回 nil")
	}
}
