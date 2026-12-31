package reconcile

import (
	"cmp"
	"fmt"
	"slices"
)

// 온톨로지 대사에서 나오는 문제 종류다. 기대 목록에 없는 봇은 Unknown을 함께 쓴다.
const (
	BotRunMismatch   Kind = "bot_run_mismatch"  // trace 수와 BotRun 수가 다름
	ProposalMismatch Kind = "proposal_mismatch" // proposed 사건 수와 Proposal 수가 다름
	NotCompared      Kind = "not_compared"      // 한쪽 수를 받지 못했거나 아직 다 모이지 않음
)

// OntologyCounts는 온톨로지에 쓰인 그날의 봇별 객체 수다. nil이면 수를 받지 못한 것이다.
type OntologyCounts struct {
	BotRuns   map[string]int
	Proposals map[string]int
}

// OntologyProblem은 온톨로지 대사에서 나온 문제 한 건이다. Records는 기록 쪽(trace, proposed 사건),
// Objects는 온톨로지 쪽(BotRun, Proposal) 수다. 그 봇의 수가 없으면 0이 아니라 nil이다.
type OntologyProblem struct {
	Bot     string `json:"bot"` // 한쪽 수를 통째로 받지 못했으면 비어 있음
	Kind    Kind   `json:"kind"`
	Records *int   `json:"records"`
	Objects *int   `json:"objects"`
	Detail  string `json:"detail"`
}

// RunOntology는 봇별 trace 수와 BotRun 수, proposed 사건 수와 Proposal 수를 대사한다.
// 봇이 한쪽에만 있으면 다른 쪽이 0이어도 불일치다. 돌려주는 값은 문제가 없어도 nil이 아니다.
func RunOntology(expect []Expectation, traces, proposed map[string]int, objects OntologyCounts) []OntologyProblem {
	known := map[string]bool{}
	for _, e := range expect {
		known[e.Bot] = true
	}
	problems := []OntologyProblem{}
	for _, c := range []struct {
		kind                   Kind
		recordName, objectName string
		records, objects       map[string]int
	}{
		{BotRunMismatch, "trace", "BotRun", traces, objects.BotRuns},
		{ProposalMismatch, "proposed 사건", "Proposal", proposed, objects.Proposals},
	} {
		if c.records == nil || c.objects == nil {
			missing := c.recordName
			if c.records != nil {
				missing = c.objectName
			}
			problems = append(problems, OntologyProblem{Kind: NotCompared, Detail: missing + " 수가 없어 비교하지 못함"})
			continue
		}
		bots := map[string]bool{}
		for _, m := range []map[string]int{c.records, c.objects} {
			for bot := range m {
				bots[bot] = true
			}
		}
		for bot := range bots {
			p := OntologyProblem{Bot: bot, Records: count(c.records, bot), Objects: count(c.objects, bot)}
			_, traced := traces[bot] // trace가 있는 봇은 Run이 이미 Unknown으로 올림
			switch {
			case p.Records == nil || p.Objects == nil || *p.Records != *p.Objects:
				p.Kind = c.kind
				p.Detail = countText(c.recordName, p.Records) + ", " + countText(c.objectName, p.Objects)
			case !known[bot] && !traced && *p.Records > 0:
				p.Kind, p.Detail = Unknown, "기대 목록에 없는 봇"
			default:
				continue
			}
			problems = append(problems, p)
		}
	}
	slices.SortFunc(problems, func(a, b OntologyProblem) int {
		return cmp.Or(cmp.Compare(a.Bot, b.Bot), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Detail, b.Detail))
	})
	return problems
}

func count(m map[string]int, bot string) *int {
	if n, ok := m[bot]; ok {
		return &n
	}
	return nil
}

func countText(name string, n *int) string {
	if n == nil {
		return name + " 수 없음"
	}
	return fmt.Sprintf("%s %d건", name, *n)
}
