package reconcile

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ai-workkit/bot-approval/reqauth"
	"github.com/ai-workkit/bot-record/langfuse"
	"github.com/ai-workkit/bot-record/record"
)

// LangfuseTraces는 Langfuse에 들어간 루트 trace 수를 TraceCounter로 쓴다.
// trace 이름(langfuse.trace.name)이 봇 이름이다.
type LangfuseTraces struct {
	Client   *langfuse.Client
	MaxPages int // 0이면 langfuse.DefaultMaxPages
}

// CountTraces는 그날 [Start, End)에 시작한 루트의 서로 다른 trace 수를 이름별로 돌려준다.
func (l LangfuseTraces) CountTraces(ctx context.Context, d Day) (map[string]int, error) {
	c := *l.Client
	if l.MaxPages > 0 {
		c.MaxPages = l.MaxPages
	}
	return c.RootTraceCounts(ctx, d.Start, d.End)
}

// maxProposalLife는 온톨로지의 액션 정의가 정할 수 있는 가장 긴 제안 기한이다(ontology의
// schema/action_type.v1.json, submission.expires_in의 maximum 86400초). 접수가 503으로 끝난 제안은 기한까지 다시 보낼 수 있다.
const maxProposalLife = 24 * time.Hour

// proposedWindow는 d에 기록한 제안이 접수될 수 있는 때다. 기록은 온톨로지의 시계, 접수는 게이트의 시계로 재고,
// 둘이 reqauth.MaxSkew보다 어긋나면 게이트가 제안을 읽지 못해 접수되지 않는다.
func proposedWindow(d Day) (from, to time.Time) {
	return d.Start.Add(-reqauth.MaxSkew), d.End.Add(maxProposalLife + reqauth.MaxSkew)
}

// LangfuseProposed는 승인 게이트가 Langfuse에 남긴 proposed 기록을 ProposedCounter로 쓴다.
type LangfuseProposed struct {
	Client   *langfuse.Client
	KeepDays int              // Langfuse가 기록을 지우지 않고 두는 날 수. 필수
	Now      func() time.Time // nil이면 time.Now
}

// CountProposed는 온톨로지가 d에 기록한 제안의 접수 수를 제안한 봇별로 돌려준다.
// 어느 봇이 언제 낸 제안인지 모르는 기록이 있거나 일부가 지워졌을 수 있는 날은 적은 수 대신 오류다.
func (l LangfuseProposed) CountProposed(ctx context.Context, d Day) (map[string]int, error) {
	now := l.Now
	if now == nil {
		now = time.Now
	}
	from, to := proposedWindow(d)
	// 저장소는 시작한 날짜에 보관 일수를 더한 날부터 지운다.
	if l.KeepDays <= 0 || !now().Before(from.Truncate(24*time.Hour).AddDate(0, 0, l.KeepDays)) {
		return nil, fmt.Errorf("보관 기간 %d일이 지나 %s의 기록이 지워졌을 수 있음", l.KeepDays, d.Label)
	}
	events, err := l.Client.ProposedEvents(ctx, from, to)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, e := range events {
		// 값은 Collector가 가린 것일 수 있어 오류에 넣지 않는다.
		recorded, err := time.Parse(time.RFC3339, e.RecordedAt)
		if err != nil {
			return nil, unknownOrigin(e, record.ProposalRecordedAt)
		}
		if recorded.Before(d.Start) || !recorded.Before(d.End) {
			continue
		}
		bot, ok := strings.CutPrefix(e.RequestedBy, "bot:")
		if !ok || bot == "" {
			return nil, unknownOrigin(e, record.RequestedBy)
		}
		out[bot]++
	}
	return out, nil
}

func unknownOrigin(e langfuse.ProposedEvent, attr string) error {
	return fmt.Errorf("trace %s의 proposed 기록 %s에 읽을 수 있는 %s가 없음", e.TraceID, e.ID, attr)
}

// HoldOpenProposals는 now에 d의 제안이 아직 접수될 수 있으면 proposed가 모자란 봇을 불일치가 아니라 NotCompared로 바꾼다.
// 수가 같으면 모두 접수된 것이고 proposed가 더 많으면 더 접수돼도 맞지 않으므로 그대로 둔다.
func HoldOpenProposals(problems []OntologyProblem, d Day, now time.Time) []OntologyProblem {
	_, closed := proposedWindow(d)
	if !now.Before(closed) {
		return problems
	}
	for i, p := range problems {
		if p.Kind != ProposalMismatch || p.Objects == nil || (p.Records != nil && *p.Records > *p.Objects) {
			continue
		}
		problems[i].Kind = NotCompared
		problems[i].Detail = fmt.Sprintf("%s. 기한이 남은 제안이 더 접수될 수 있음, %s 뒤에 다시 대사", p.Detail, closed.Format(time.RFC3339))
	}
	return problems
}
