// Package fetch は「取得ループ」1 回分の処理を行う。
// HOPE から課題を取得してキャッシュに保存し、トークンの状態（有効・失効）を記録する（FR-01, FR-06）。
package fetch

import (
	"context"
	"errors"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/store"
	"github.com/molk7i/kadai-bot/internal/token"
)

// Horizon は何日先までの締切を取得するか（docs/03-specification.md 3.2）。
const Horizon = 8 * 24 * time.Hour

// Source は課題を返す部分（テストで差し替える）。
type Source interface {
	Assignments(ctx context.Context, from, to time.Time, modules []string) ([]hope.Assignment, error)
}

// TokenEvent はトークンの状態の変化。
type TokenEvent int

const (
	TokenNoChange  TokenEvent = iota
	TokenExpired              // 有効 → 無効になった（1 回だけ）
	TokenRecovered            // 無効 → 有効に戻った
)

func (e TokenEvent) String() string {
	switch e {
	case TokenExpired:
		return "expired"
	case TokenRecovered:
		return "recovered"
	}
	return "no-change"
}

// Result は 1 回分の結果。
type Result struct {
	Assignments int        // 取得した課題の数（失敗したら 0）
	Token       TokenEvent // トークンの状態の変化
}

// Fetcher は取得ループの 1 回分を行う。
type Fetcher struct {
	Source    Source
	Store     *store.Store
	TokenFile token.File
	Modules   []string
	Now       func() time.Time
}

// Fetch は課題を取得してキャッシュを更新する。
// トークンが無効なときは、キャッシュは前回のまま残し、失効を記録して TokenExpired を返す（エラーは返す）。
func (f *Fetcher) Fetch(ctx context.Context) (Result, error) {
	now := f.Now()
	list, fetchErr := f.Source.Assignments(ctx, now, now.Add(Horizon), f.Modules)

	invalid := errors.Is(fetchErr, hope.ErrInvalidToken) || errors.Is(fetchErr, hope.ErrNoToken)
	if fetchErr != nil && !invalid {
		// 通信エラーなど：トークンの状態は分からないので何も変えない
		return Result{}, fetchErr
	}

	meta, _ := f.TokenFile.ReadMeta() // 読めなくても検知は続ける（寿命が計算できないだけ）

	var res Result
	err := f.Store.Update(func(s *store.State) error {
		if invalid {
			if !s.TokenAlerted {
				s.TokenAlerted = true
				s.HopeToken.ExpiredAt = now
				if d := lifetimeDays(meta.ObtainedAt, now); d > 0 {
					s.HopeToken.LifetimeDays = d
				}
				res.Token = TokenExpired
			}
			return nil
		}
		s.HopeCache = store.HopeCache{FetchedAt: now, Assignments: list}
		s.HopeToken.LastValidAt = now
		if s.TokenAlerted {
			s.TokenAlerted = false
			res.Token = TokenRecovered
		}
		res.Assignments = len(list)
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	if invalid {
		return res, fetchErr
	}
	return res, nil
}

// lifetimeDays は取得から失効までの日数。取得日時が分からなければ 0。
func lifetimeDays(obtained, expired time.Time) float64 {
	if obtained.IsZero() || !expired.After(obtained) {
		return 0
	}
	return expired.Sub(obtained).Hours() / 24
}
