# 평가 기록을 Langfuse Score로 보내기

- 이슈 #41, #25. 봇이 JSON Lines로 남긴 평가를 `cmd/botrecord-score`가 Langfuse Score로 보냄
- 기준: Langfuse 4.98.0(`ai-workkit/bot-deploy`가 고정한 판). 2026-12-31에 소스와 공식 문서로 확인함

## 명령

```sh
# LANGFUSE_BASE_URL, LANGFUSE_PUBLIC_KEY, LANGFUSE_SECRET_KEY는 환경 변수로 준다
botrecord-score [-runs runs.jsonl [-bot work-bot]] < scores.jsonl
botrecord-score -outcomes < outcomes.jsonl   # 온톨로지의 collector outcome export가 쓴 판정
```

| 종료 코드 | 뜻 |
|---|---|
| 0 | 모든 줄을 보냄 |
| 1 | 보내지 못한 줄이 있음. stderr 마지막에 `보내지 못한 줄: 3, 4` |
| 2 | 옵션, 환경 변수, `-runs` 파일 오류. 보낸 것 없음 |

- 보낸 줄은 stdout에 `line=<줄> trace_id=… score_id=…`
- 다시 보낼 때는 같은 파일을 통째로 넣음. 이미 보낸 줄은 늘지 않음

## 입력 한 줄

```json
{"trace_id":"f58ad1ec954cbfab9824e4fecf59c414","name":"finding_label","value":"missed","subject":"finding-1"}
{"run_id":"Ev01","name":"answer_resolved","evidence":"reaction/x","value":"true","at":"2026-12-25T00:00:00Z"}
```

| 필드 | 뜻 | Langfuse로 보냄 |
|---|---|---|
| `trace_id` | 대상 trace. `run_id`와 둘 중 하나만 | O |
| `run_id` | `bot.event_id`. `-runs`의 실행 기록에서 trace id를 구함 | X |
| `name` | `schema/bot-record.yaml`의 `score`에 있는 이름 | O |
| `value` | 스키마의 종류에 맞는 값. 참과 거짓은 `"true"`, `"false"`도 받음 | O |
| `subject` | 한 trace에 같은 이름이 여럿일 때 구분하는 값. 예: 지적 id | X. Score id의 해시에만 씀 |
| `at` | 판정 시각. 같은 대상의 판정이 여럿이면 가장 늦은 것만 보냄. 같거나 없으면 뒤의 줄 | X |
| `evidence` | 근거 | X. 받기만 함 |

- 모르는 필드가 있으면 그 줄을 거부함. 메모나 사람 id가 섞인 형식을 모르고 받지 않으려는 것
- Langfuse로 나가는 항목은 `id`, `traceId`, `name`, `value`, `dataType`, `environment`, `timestamp` 일곱뿐임. `comment`와 `metadata`는 보내지 않음
- Score는 Collector를 거치지 않고 Langfuse API로 바로 가므로 Collector의 가림이 적용되지 않음. 그래서 자유 글을 담는 항목을 아예 두지 않음
- 거부 사유에는 받은 값을 적지 않음

| 스키마 | `dataType` | 값 |
|---|---|---|
| `bool` | `BOOLEAN` | 1, 0 |
| `number` | `NUMERIC` | 수 |
| 목록 | `CATEGORICAL` | 목록의 문자열 |

## 온톨로지의 판정

`-outcomes`를 주면 온톨로지의 `collector outcome export`가 쓴 줄을 읽어 있는 Score 이름으로 바꿈. 형식과 대응의 원본은 온톨로지의 `docs/design/outcomes.md`

```sh
collector outcome export > outcomes.jsonl && botrecord-score -outcomes < outcomes.jsonl
```

- 파이프로 바로 잇지 않음. 내보내기가 실패하면 빈 입력이 되어 보낸 것 없이 종료 코드 0이 나옴

| `kind`(대상이 제안) | 값 | Score |
|---|---|---|
| `reverted_within_14d` | `true` | `revert_or_fix_within_14d`에 `true` |
| `reverted_within_14d` | `false` | 남기지 않음. Score의 `false`는 후속 수정도 없었다는 뜻인데 온톨로지는 핫픽스를 모름 |
| `wrong_block` | `true` | 남기지 않음. 맞는 이름이 없음 |
| `assignee_accepted`, `p50_delta_ms` | 스키마의 종류 | 같은 이름, 같은 값. 온톨로지가 아직 기록하지 않음 |

| `kind`(대상이 지적) | 값 | Score |
|---|---|---|
| `applied_before_merge`, `outdated_7d`, `finding_label` | 스키마의 종류 | 여기서 남기지 않음. `trace_id`가 있어도 같음 |

- 지적의 Score는 `review-bot`의 `score export`만 보냄. 지적을 낸 실행의 trace를 아는 쪽이 거기이고, 두 길로 보내면 `subject`가 달라 Score가 둘이 됨
- 표에 없는 `kind`의 줄은 거부함

- 남기지 않는 판정도 아래 검사를 거침. 통과한 것은 stdout 끝에 `건너뜀 applied_before_merge 3건`처럼 종류마다 수로 적음. 종료 코드에는 영향이 없음
- 거부한 줄은 평가 기록과 같이 「보내지 못한 줄」에 적고 종료 코드 1. 모르는 `kind`와 필드, 스키마에 맞지 않는 값, `true`가 아닌 `wrong_block`, `outcome:<kind>:<대상>`이 아닌 `id`, 없는 `decided_at`, `kind`에 맞지 않는 대상(지적의 `kind`인데 제안이거나 그 반대)
- `subject` 자리에는 판정의 `id`를 씀. 온톨로지는 늘 전체를 내보내고 `id`는 판정마다 하나라, 다시 읽어도 Score는 하나임. 한 실행이 낸 제안이 여럿이어도 겹치지 않음
- 보낼 판정의 `trace_id`가 비었으면 거부함. 줄에 `run_id`가 없어 `-runs`와 `-bot`으로 고를 수 없음. `-outcomes`와 `-runs`를 함께 주면 종료 코드 2

## 다시 보내도 늘지 않게

- Score id는 trace id, 이름, `subject`를 NUL로 이은 SHA-256의 앞 32자. 값은 넣지 않으므로 판정이 바뀌면 같은 Score의 값이 바뀜
- `timestamp`는 대상 trace의 루트 시작 시각
  - scores 테이블의 정렬 키가 프로젝트, 날짜(`timestamp`), 이름, id라 id가 같아도 날짜가 다르면 따로 남음([`0003_scores.up.sql`](https://github.com/langfuse/langfuse/blob/v4.98.0/packages/shared/clickhouse/migrations/canonical/0003_scores.up.sql)). API 문서도 같은 id와 timestamp로 다시 보내라고 적음([`scores.yml`](https://github.com/langfuse/langfuse/blob/v4.98.0/fern/apis/server/definition/scores.yml))
  - 보내지 않으면 받은 시각이 들어가 다음 날 다시 보낼 때 늘어남. 판정 시각은 판정이 바뀔 때 달라짐. trace의 시작 시각은 바뀌지 않음
  - 대신 Langfuse의 Score 날짜는 판정한 날이 아니라 실행한 날임
- `environment`는 대상 trace의 것. 환경으로 거를 때 실행과 평가가 함께 나옴

## 대상 trace

- 보내기 전에 Observations API v2로 루트를 찾음. 없으면 그 줄을 보내지 않고 알림. Langfuse는 없는 trace의 Score도 받으므로 먼저 확인해야 함
- trace가 방금 들어왔으면 아직 조회되지 않을 수 있음. 나중에 같은 파일을 다시 보냄
- `run_id`는 `-runs` 파일의 `record.Run`에서 `StableTraceID`로 trace id를 구함. `botrecord-emit -batch`나 `Options.StableIDs`로 보낸 실행에만 맞음. 무작위 id로 보낸 실행은 `trace_id`를 적어야 함
- 같은 봇의 같은 `run_id`가 여럿이면 가장 늦게 끝난 실행을 씀
- 메시지 하나로 여러 봇이 돌면 `bot.event_id`가 같음. `-runs`에 여러 봇의 실행이 섞였으면 `-bot`으로 고름. 고르지 않으면 겹치는 `run_id`의 줄을 거부함

## 실패

| 실패 | 처리 |
|---|---|
| 형식, 모르는 이름, 틀린 값, 대상 없음, Langfuse의 400 | 그 줄을 알리고 다음 줄로 감 |
| 연결, 인증, 5xx, 두 번째 429 | 멈춤. 아직 보내지 않은 줄도 「보내지 못한 줄」에 적음 |
| 200인데 응답의 id가 다름 | 실패로 봄. 다른 서버나 로그인 화면이 답한 경우를 성공으로 세지 않음 |

- 한 건씩 보냄. 여러 건을 한 요청에 담으면 일부만 실패했을 때 응답에서 어느 줄인지 알 수 없음([`scores/index.ts`](https://github.com/langfuse/langfuse/blob/v4.98.0/web/src/pages/api/public/scores/index.ts))

## 봇마다 남기는 형식

| 봇 | 그대로 되는지 | 필요한 일 |
|---|---|---|
| `work-bot` 피드백 | `route_label`, `helpful_reaction`, `intervention_should_not_have`, `answer_resolved`를 그대로 읽음 | 실행을 `botrecord-emit -batch`나 `StableIDs`로 보내야 `-runs`로 이어짐 |
| `review-bot` 채점 보고서 | `reviewbot score export`가 바꿈 | 실행 기록(`--runs`)이 있어야 trace id를 구함. `score followup`의 결과는 받지 않음 |
| `ops-board` 투표 | 못 보냄 | 대상이 trace가 아니라 알림이고 누른 사람 id가 들어 있음 |

`review-bot`의 보고서를 바꿔 보내는 예. 판정하지 못한 지적(`null`)은 뺌

```sh
reviewbot score export --report merged.json --runs runs.jsonl --out scores.jsonl && botrecord-score < scores.jsonl
```

## 안전장치와 테스트

| 안전장치 | 빼면 실패하는 테스트 |
|---|---|
| 정해진 id, trace의 시각과 환경, 보내는 항목 | `TestScore_SendTwice` |
| 늦은 판정만 보냄, 값이 바뀌면 바꿈 | `TestScore_ChangedVerdictReplaces` |
| 모르는 이름·필드, 틀린 값, 대상 없음 거부 | `TestScore_RejectsLines`, `TestScoreValue` |
| 남은 줄과 종료 코드 | `TestScore_PartialFailure` |
| 늦게 끝난 실행, 같은 이벤트의 다른 봇 | `TestScore_LatestRunWins`, `TestScore_SameEventOtherBot` |
| 응답 id, 400 구분, 429 한 번 | `TestCreateScore_Errors`, `TestCreateScore_RetriesOnce` |
| 가장 이른 루트, 페이지 상한 | `TestFindTrace`, `TestFindTrace_Errors` |
| kind 대응, 건너뛰는 판정 | `TestOutcome_Table` |
| 모르는 kind와 필드, 틀린 값, 맞지 않는 `id`와 대상, 빈 trace 거부 | `TestOutcome_Rejects` |
| 판정마다 Score 하나, 건너뛴 수, 종료 코드 | `TestOutcome_SendTwice` |
| `-outcomes`와 `-runs` | `TestOutcome_Options` |

## 확인 못 한 것과 한계

- 실제 Langfuse에 보내 보지 않음. 가짜 서버가 scores 테이블과 같은 키로 저장하는 것까지만 확인함
- 온톨로지의 판정은 아직 실제로 생기지 않음. 규칙이 읽는 값을 만드는 쪽이 없음. 시험 데이터로 기록한 판정을 `outcome.Export`로 내보내 읽는 것까지 확인함
- `finding_label`은 아직 보내는 곳이 없음. `score export`는 `applied_before_merge`와 `outdated_7d`만 바꿈
- 온톨로지가 판정을 내보낸 뒤 지우거나 비공개로 바꿔도 이미 보낸 Score는 남음
- 종료 코드 0은 Langfuse가 접수했다는 뜻임. 저장은 worker가 뒤에서 하므로 거기서 실패한 것은 이 명령이 알 수 없음
- Langfuse는 같은 키의 행을 뒤에서 합침. 다시 보낸 직후에는 잠시 두 건으로 보일 수 있음
- `subject`를 바꾸거나 빼면 다른 Score가 됨. 이미 보낸 Score를 지우는 기능은 없음
- `bot-deploy`의 네트워크 정책은 Langfuse 접속을 Collector와 일일 대사에만 열어 둠. 클러스터 안에서 돌리려면 그쪽에 허용을 더해야 함
