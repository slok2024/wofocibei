package catalog

import (
	"sync"

	"github.com/liuzl/gocc"
)

var (
	s2tOnce sync.Once
	t2sOnce sync.Once
	s2tInst *gocc.OpenCC
	t2sInst *gocc.OpenCC
	s2tMu   sync.Mutex
	t2sMu   sync.Mutex
)

func ensureS2T() {
	s2tOnce.Do(func() {
		s2tInst, _ = gocc.New("s2t")
	})
}

func ensureT2S() {
	t2sOnce.Do(func() {
		t2sInst, _ = gocc.New("t2s")
	})
}

// ToTraditional converts simplified Chinese query to traditional Chinese.
func ToTraditional(s string) string {
	if s == "" {
		return s
	}
	ensureS2T()
	if s2tInst == nil {
		return s
	}
	s2tMu.Lock()
	defer s2tMu.Unlock()
	out, err := s2tInst.Convert(s)
	if err != nil {
		return s
	}
	return out
}

// ToSimplified converts traditional Chinese text to simplified Chinese.
func ToSimplified(s string) string {
	if s == "" {
		return s
	}
	ensureT2S()
	if t2sInst == nil {
		return s
	}
	t2sMu.Lock()
	defer t2sMu.Unlock()
	out, err := t2sInst.Convert(s)
	if err != nil {
		return s
	}
	return out
}
