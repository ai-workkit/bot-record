# bot-record

여러 봇(리뷰, 배포 확인, 화면 QA, 관측판, 메신저, 위키, 현황판, 가상 고객)이 함께 쓰는 기록 저장소다.

- 목적: 봇이 내린 판정을 머지·되돌림·채택 같은 사람의 결과와 맞춰 다시 채점한다
- 개인 프로젝트로 만들고, 나중에 회사 환경에서 검증한다
- 사내 자료, 사내 주소, 토큰은 넣지 않는다. 회사 쪽 값은 설정으로 받는다

## 구조와 기술

<!-- archdeck:figure -->
<a href="README-diagrams/bot-record-tech.svg#gh-light-mode-only"><img alt="bot-record의 구조와 기술" src="README-diagrams/bot-record-tech.svg"></a><a href="README-diagrams/bot-record-tech.dark.svg#gh-dark-mode-only" style="display:none"><img alt="bot-record의 구조와 기술" src="README-diagrams/bot-record-tech.dark.svg"></a>

<details><summary>dg</summary>

```dg
fig bot-record-tech "bot-record의 구조와 기술" box=row
cols a b c
rows r1 r2 r3 r4
node runs "봇의 실행 기록" "record.Run 형식" icon=file col=a row=r1
node emit "기록 보내기" "OpenTelemetry Go SDK" icon=metrics col=b row=r1
node otel "OTel Collector" "OTLP/HTTP 수신" icon=sink col=c row=r1
node verdict "판정 기록" "봇의 평가, 온톨로지 판정" icon=file col=a row=r2
node score "평가 보내기" "Go net/http" icon=quality col=b row=r2
node lf "Langfuse" "Observations v2, Scores" icon=org col=c row=r2
node calls "호출 기록" "하루 한 파일" icon=file col=a row=r3
node daily "일일 대사" "Go 명령, HMAC-SHA256" icon=contract col=b row=r3
node onto "온톨로지" "하루 수 API" icon=graph col=c row=r3
node journal "software-factory 저널" "SQLite" icon=storage col=a row=r4
node conv "저널 변환, 기준선" "modernc.org/sqlite" icon=pipeline col=b row=r4
node gh "GitHub" "REST API" icon=org col=c row=r4
zone own "bot-record" kind=ours : emit score daily conv
runs -> emit "JSON"
emit -> otel "OTLP"
otel -> lf "OTLP" k=ctrl
verdict -> score "JSON Lines"
score -> lf "HTTPS" k=ctrl
calls -> daily "JSON Lines"
daily -> lf "HTTPS" k=rule
daily -> onto "HTTPS" k=ctrl
journal -> conv "SQL" k=rule
conv -> gh "HTTPS" k=rule
legend line data "전달"
legend line rule "읽기"
legend line ctrl "운영 전"
```

</details>
<!-- /archdeck:figure -->

- 모두 Go 라이브러리와 한 번 돌고 끝나는 명령이다. 상주하는 서버와 자기 DB는 없다
- 「운영 전」은 코드나 설정은 있지만 실제 서비스끼리 이어 돌리지 않은 연결이다. Collector에서 Langfuse로 보내는 설정은 `bot-deploy`에 있다. 이 저장소의 Collector 설정은 로컬 확인용이라 받은 것을 화면에만 낸다

| 무엇 | 기술 | 쓰는 곳 |
|---|---|---|
| 언어 | Go | 전체 |
| 기록 스키마 | YAML(`go.yaml.in/yaml/v4`) | `schema/bot-record.yaml` |
| 실행 기록 전송 | OpenTelemetry Go SDK, OTLP/HTTP protobuf | `otelrecord/`, `cmd/botrecord-emit` |
| 평가와 조회 | Langfuse 공개 API, `net/http` | `langfuse/`, `cmd/botrecord-score` |
| 일일 대사 | JSON Lines 파일, Langfuse, 온톨로지 API(HMAC-SHA256 서명) | `reconcile/`, `cmd/reconcile-daily` |
| 저널 읽기 | SQLite 읽기 전용, `modernc.org/sqlite`(cgo 없음) | `sfjournal/`, `baseline/` |
| 로컬 확인 | OpenTelemetry Collector(Docker) | `deploy/collector/` |

## 원칙

1. 되돌리기 어려운 동작은 사람이 승인한다. 봇은 `{action, target, reason}` 제안만 낸다. 승인은 `bot-approval` 게이트가, 실행은 서명을 검증하는 `bot-guard` 실행기가 한다
2. 모든 실행을 `record/` 스키마로 기록하고, 사람이 확정한 결과로 다시 채점한다
3. 봇 호출 수와 기록 수를 매일 대조한다(`reconcile/`). 불일치는 정상으로 보지 않는다

수집과 확인은 규칙 코드가 하고, 모델은 글과 설명만 쓴다.

## 저장소 나눔

| 저장소 | 담는 것 | 상태 |
|---|---|---|
| `bot-record` (이곳) | 공통 기록 스키마, 일일 대사, 재채점, 전체 계획과 영역 설계 | 생성됨 |
| `bot-approval` | 버튼 뒤 승인 게이트. 승인 규칙과 서명 발급 | 생성됨 |
| `bot-guard` | 승인 서명 검증 실행기, 에이전트 샌드박스 런처, 읽기 전용 도구 프록시(Rust). 쓰기 열쇠는 여기에만 | 생성됨 |
| `review-bot` | 중앙 재사용 워크플로, 지적 분류, 정답 PR 세트, 이해 체크 문제 | 생성됨(1단계) |
| `deploy-check` | 배포 확인 Job, 기대값 저장소, 배포 노트 | 생성됨(2단계) |
| `ui-qa` | Playwright TC, 단언 보호, 가상 고객 실험 폴더 | 생성됨(3단계) |
| `ops-board` | 늘 느린 곳 규칙, 알림 투표, 이슈 후보, 차단 후보 | 생성됨(4·5단계) |
| `work-bot` | 메신저 수신과 규칙 분기, 현황판 | 생성됨(6·8단계) |
| `bot-runtime` | 공용 런타임: 이벤트 관문, 디스패처, 공용 워커, 예산, 게시기, 봇 정의(`bots/`) | 생성됨 |
| `bot-deploy` | 사내 쿠버네티스·Compose·로컬 배포, Postgres·Temporal 자체 운영 구성 | 생성됨 |
| `ontology` | 온톨로지 서비스: 객체·링크 정의, 질의·제안·권한 API, 수집기, 액션 유형 | 서비스로 확장 |
| `software-factory` | 일감을 코딩 에이전트에게 맡기고 저장소의 검증을 통과한 것만 PR로 올림. 저널을 `sfjournal/`이 읽음 | 기존 저장소를 이어서 사용 |
| `llm-wiki` | 원본·관찰·규범으로 나눈 위키, 담당 찾기 | 기존 저장소를 이어서 사용 |
| `data-check` | Flink 작업의 되돌리기 판단과 멈춘 커밋 진단, 표 비교. 읽기만 함 | 생성됨 |
| `incident-check` | 장애를 문제로 저장하고 AI의 원인 분석을 채점 | 생성됨 |

- 1~9단계의 저장소는 2026-12-22에 모두 만들었다
- 각 저장소의 이슈와 마일스톤이 그 단계의 작업 목록이다
- 영역 설계 원본은 `areas/`에 있다

## 폴더

| 경로 | 내용 | 상태 |
|---|---|---|
| `record/` | 봇 공통 기록: span 속성 키, 레코드 검사, 제안 형식, 판정 라벨 | 코드 |
| `otelrecord/` | `record.Run`을 OTel span 트리로 기록, GenAI·Langfuse 속성 이름 대응, traceparent 전파 | 코드 |
| `cmd/botrecord-emit` | JSON 실행 기록 한 건을 OTLP HTTP/protobuf로 보냄. 송신 오류는 종료 코드 1, 입력·검사 오류는 2. `-batch`는 JSON Lines 여러 건을 다시 보내도 겹치지 않게 보내고, 보내지 못한 줄이 있으면 1 | 코드 |
| `deploy/collector/` | 로컬 확인용 OTel Collector 설정(OTLP HTTP 수신, debug 출력) | 코드 |
| `reconcile/` | 일일 대사: 불일치, 침묵, 등록 안 된 봇, 수집 멈춤, 온톨로지 `BotRun`·`Proposal` 수 불일치(파일이나 온톨로지 API) | 코드 |
| `deploy/reconcile/expect.json` | 일일 대사의 운영 기대 봇 목록 | 설정 |
| `langfuse/` | Langfuse 공개 API 클라이언트. Observations v2 조회(`reconcile-daily -traces langfuse`)와 Score 쓰기(`botrecord-score`) | 코드 |
| `langfuse/langfusetest/` | 테스트용 가짜 Langfuse. 봇 저장소의 테스트도 씀 | 코드 |
| `cmd/botrecord-score` | 봇의 평가 기록이나 온톨로지의 판정(`-outcomes`) JSON Lines를 Langfuse Score로 보냄. 다시 보내도 늘지 않음. 보내지 못한 줄이 있으면 종료 코드 1. 형식과 보내는 항목은 `docs/design/score-push.md` | 코드 |
| `usage/`, `cmd/botrecord-usage` | 실행 기록 JSON Lines에서 기간(하루, ISO 주)과 봇별 실행 수, 토큰, 비용을 더해 표나 JSON으로 냄. 네트워크를 쓰지 않음. 합에서 빠진 줄이 있으면 종료 코드 1, 옵션·파일 오류는 2 | 코드 |
| `callog/` | 봇이 실행마다 남기는 호출 기록(`<날짜>.jsonl`, UTC 하루 한 파일)과 봇별 trace 수 세기 | 코드 |
| `cmd/reconcile-daily` | 일일 대사 명령. 문제나 수집 오류가 있으면 종료 코드 1, 인자 오류는 2 | 코드 |
| `sfjournal/` | software-factory SQLite 저널을 읽기 전용으로 읽어 `record.Run`으로 바꿈. 대응표는 `docs/sf-journal-mapping.md` | 코드 |
| `cmd/sfjournal-convert` | 저널 변환·검사 명령. 검사 실패가 있으면 종료 코드 1, 옵션·저널 열기·모르는 outcome은 2 | 코드 |
| `baseline/` | 기준선 지표 계산(재시도 소진율, 무수정 머지율, 티켓당 사람 개입). 값과 정의는 `docs/baseline.md` | 코드 |
| `cmd/baseline` | 저널 복사본과 GitHub에서 기준선 표를 출력 | 코드 |
| `schema/` | 기록 스키마 원본 `bot-record.yaml`과 거기서 Score 이름·값 종류를 읽는 코드 | 코드 |
| `areas/01-review` ~ `areas/09-virtual-users` | 단계별 원문 메모와 [docs/plan.md](docs/plan.md) 연결 | 설계 |
| `docs/` | 단계 계획, 스키마 설명, 지표, 위험, 출처 | 설계 |

## 일일 대사 실행

```sh
go run ./cmd/reconcile-daily -expect expect.json -calls-dir DIR -traces-file FILE [-day YYYY-MM-DD] [-json]
go run ./cmd/reconcile-daily -expect expect.json -calls-dir DIR -traces langfuse [-day YYYY-MM-DD] [-json]
# 온톨로지 대사까지. 위 두 명령 어느 쪽에나 붙인다
go run ./cmd/reconcile-daily -expect expect.json -calls-dir DIR -traces-file FILE -ontology-file FILE -proposed-file FILE
# 온톨로지 수를 파일 대신 API로 받는다
go run ./cmd/reconcile-daily -expect expect.json -calls-dir DIR -traces-file FILE \
  -ontology-url https://ontology.example -ontology-key-file KEYFILE -proposed-file FILE
# proposed 사건 수도 파일 대신 Langfuse에서 센다
go run ./cmd/reconcile-daily -expect expect.json -calls-dir DIR -traces langfuse \
  -ontology-url https://ontology.example -ontology-key-file KEYFILE -proposed langfuse -langfuse-keep-days 90
```

- 하루는 UTC `[00:00Z, 다음 날 00:00Z)`. `-day` 기본값은 UTC 기준 어제
- 호출 수는 그날 호출 기록의 서로 다른 `trace_id` 수. 재시도는 같은 trace에 붙는다
- 운영 기대 목록: `deploy/reconcile/expect.json`. 새 봇은 여기에 등록한다. 호출형 봇의 `min_runs`는 0
- 예시 입력: `cmd/reconcile-daily/testdata/`
- `-traces langfuse`
  - 환경 변수 `LANGFUSE_BASE_URL`, `LANGFUSE_PUBLIC_KEY`, `LANGFUSE_SECRET_KEY`로 Observations API v2를 읽는다
  - 루트 observation의 `traceName`별 서로 다른 `traceId` 수를 센다
  - `-traces-file`과 함께 쓸 수 없다(종료 코드 2)
  - 평문 http는 루프백 주소에만 허용한다
- 페이지가 50개를 넘으면 잘린 수로 대사하지 않고 오류로 끝낸다
- 429는 `Retry-After`만큼 한 번 기다린 뒤 다시 시도한다

### 온톨로지 대사

| 비교 | 기록 쪽(`records`) | 온톨로지 쪽(`objects`) | 다르면 |
|---|---|---|---|
| 실행 | trace 수(`-traces`) | `BotRun` 수(`-ontology-file`이나 `-ontology-url`의 `bot_runs`) | `bot_run_mismatch` |
| 제안 | `proposed` 사건 수(`-proposed-file`의 `proposed`나 `-proposed langfuse`) | `Proposal` 수(같은 곳의 `proposals`) | `proposal_mismatch` |

```json
{"day":"2026-12-22","bot_runs":{"review-bot":5},"proposals":{"review-bot":1}}
{"day":"2026-12-22","proposed":{"review-bot":1}}
```

- 온톨로지 수와 `proposed` 사건 수(`-proposed-file`이나 `-proposed langfuse`)는 함께 준다. 한쪽만 주면 종료 코드 2. 둘 다 주지 않으면 온톨로지 대사를 하지 않고 출력도 전과 같다
- 봇 이름은 `bot.id`다. `bot:` 접두사를 붙이지 않는다
- `proposed`는 사건을 남긴 `bot-approval`이 아니라 제안한 봇으로 센다
- `proposals`에는 접수되지 않은 `refused` 제안을 넣지 않는다. 이런 제안에는 `proposed` 사건이 없다
- 봇이 한쪽에만 있으면 불일치다. 다른 쪽이 0이어도 같다. 없는 수는 0이 아니라 텍스트에서 `-`, JSON에서 `null`로 적는다
- 양쪽에 모두 없는 봇은 보고하지 않는다. 돌아야 하는 봇이 돌지 않은 것은 `min_runs`가 잡는다
- 파일이 없거나 깨졌거나 날짜가 다르면 그 비교를 `not_compared`로 올리고 종료 코드 1. 필드가 빠지거나 값이 `null`인 것도 오류다. 하나도 없는 날은 `{}`로 적는다
- 문제는 JSON의 `ontology_problems`에 적는다. 대사했는데 문제가 없으면 빈 배열, 대사하지 않았으면 필드가 없다

#### 온톨로지에 바로 묻기

- `-ontology-url`은 온톨로지의 `GET /v1/daily-counts?day=…`를 부른다. 응답은 `-ontology-file`과 같은 모양이고 같은 검사를 거친다. 두 옵션을 함께 주면 종료 코드 2
- `bot-approval`의 `reqauth`로 서명한다. 호출자 이름은 `bot-record`. 온톨로지의 키 파일에 같은 이름과 키가 있어야 한다
- 키(16진 64자)는 `-ontology-key-file`의 파일로만 받는다. 키, 키 파일의 경로, 응답 본문은 출력하지 않는다. 온톨로지가 문서에 적은 `code`만 옮긴다
- 평문 http는 루프백 주소에만 허용한다. 리다이렉트는 따라가지 않는다
- 받은 수로 읽는 것은 그날의 날짜가 적힌 200뿐이다. 나머지는 불일치가 아니라 `not_compared`이고 이유는 `error` 줄에 나온다. 종료 코드는 둘 다 1

| 응답 | 할 일 |
|---|---|
| 409 `day_not_countable` | 끝나지 않은 날이거나 보관 기간(13개월)이 지난 날. 날짜를 확인한다. 다시 불러도 같다 |
| 401 `unauthorized` | 키와 두 기계의 시계를 확인한다. 5분 넘게 어긋나도 거부된다 |
| 503 `daily_counts_unavailable`, 연결 실패 | 다시 부른다. 자동으로 다시 부르지는 않는다 |
| 다른 날짜, 모르는 필드, 64KiB를 넘는 응답 | 주소와 온톨로지의 버전을 확인한다 |

#### `proposed` 사건을 Langfuse에서 세기

- `-proposed langfuse`는 `-traces langfuse`와 같은 환경 변수로 Observations API v2를 읽는다. `-proposed-file`과 함께 쓸 수 없다(종료 코드 2)
- `bot-approval`이 접수할 때 남긴 span(`bot.event=proposed`)을 `bot.requested_by`(제안한 봇)별로 센다. 날은 접수한 시각이 아니라 `bot.proposal_recorded_at`(온톨로지가 제안을 기록한 때)으로 나눈다. 온톨로지의 하루 수가 같은 값으로 나뉘어 자정을 넘겨 접수한 제안도 양쪽에서 같은 날이다
- 그래서 그날이 아니라 그날 00:00Z의 5분 전부터 다음 날 00:00Z의 24시간 5분 뒤까지 접수된 것을 읽는다. 24시간은 온톨로지의 액션 정의가 정할 수 있는 가장 긴 제안 기한(`submission.expires_in`의 상한 86400초)이다. 503 뒤에 다시 보낸 제안이 기한 직전에 접수될 수 있다. 5분은 두 서비스의 시계가 어긋날 수 있는 한도(`reqauth.MaxSkew`)다. 온톨로지가 상한을 늘리면 `reconcile`의 `maxProposalLife`도 늘린다
- 그 구간이 끝나기 전에 모자란 봇은 `proposal_mismatch`가 아니라 두 수를 적은 `not_compared`다. 상세에 적힌 시각 뒤에 다시 돌린다. 수가 같으면 모두 접수된 것이라 바로 일치로 끝난다. 사건이 더 많으면 기다려도 맞지 않으므로 바로 불일치다
- 일부만 셀 수 있으면 수를 내지 않고 `not_compared`로 올린다. 종료 코드 1

| 경우 | 할 일 |
|---|---|
| 읽는 구간에 기록한 때가 없는 기록이 있거나, 그날 기록에 봇이 없음 | `ontology`와 `bot-approval`이 두 속성을 남기는 버전인지 본다. 올린 날까지는 옛 기록이 섞여 견주지 못하고 다음 날부터 견준다 |
| 보관 기간이 지난 날 | `-langfuse-keep-days`는 Langfuse의 보관 일수(`bot-deploy`의 `LANGFUSE_RETENTION_DAYS`)다. 지워진 날을 0건으로 세지 않도록 꼭 준다. 구간이 전날에 걸쳐 하루 일찍 거부한다 |
| 페이지 50개 초과, 응답 실패, 모르는 모양의 응답 | `-traces langfuse`와 같다 |

#### 언제 돌리나

- 자정(UTC) 직후에는 돌리지 않는다. 온톨로지는 끝난 날이면 아직 오지 않은 span이 있어도 200으로 답하므로 없는 불일치가 나온다
- 루트 span은 실행이 끝나야 나가는데 수는 시작한 날에 세어진다. 23:59에 시작해 1시간 걸린 실행은 00:59 뒤에야 들어온다
- 하루가 끝난 뒤 가장 오래 걸리는 실행의 제한 시간에 Collector가 다시 보내는 시간을 더한 만큼 기다린다. 잰 값이 없으므로 03:00Z(한국 12시)로 시작해 보고 고친다
- `-day`를 주지 않으면 UTC 기준 어제라 03:00Z와 23:59Z 사이에 돌리면 막 끝난 날을 본다
- 불일치가 나오면 몇 시간 뒤 같은 `-day`로 다시 돌린다. 사라지면 늦게 온 것이고 남으면 빠진 것이다

## 로컬 Collector 확인

```sh
docker run --rm -p 127.0.0.1:4318:4318 \
  -v "$PWD/deploy/collector/config.yaml:/etc/otelcol/config.yaml:ro" \
  otel/opentelemetry-collector:0.167.0 --config=/etc/otelcol/config.yaml
go run ./cmd/botrecord-emit -endpoint http://127.0.0.1:4318/v1/traces -service bot-record-dev < cmd/botrecord-emit/testdata/run.json
# Collector 출력에서 bot.id, gen_ai.operation.name, execute_tool 자식 span 확인
```

- `-environment local`처럼 Langfuse 환경 이름을 붙일 수 있다. 비우면 보내지 않고 Langfuse가 `default`로 저장한다. 대사는 환경을 나눠 세지 않는다
- 여러 건은 `-batch < runs.jsonl`. 같은 실행을 다시 보내도 같은 trace가 된다. 끊기면 `-from <줄>`로 이어서 보낸다. software-factory 저널을 보내는 순서는 [대응표](docs/sf-journal-mapping.md)의 「보내기」 절
- 엔드포인트는 경로까지 적는다. 평문 `http`는 루프백 주소에만 허용한다.
- 인증 헤더는 명령줄 인자로 받지 않고 `OTEL_EXPORTER_OTLP_TRACES_HEADERS`로 넘긴다.
- `otlptracehttp`는 송신 실패(4xx·연결 거부)를 `Shutdown` 반환값으로 알리지 않고 전역 오류 처리기로만 보고한다
- `botrecord-emit`은 처리기로 오류를 모아 종료 코드 1로 낸다
- 이 패키지를 직접 쓰는 쪽도 `otel.SetErrorHandler`를 걸어야 실패를 알 수 있다
- `NewProvider`는 모든 span을 기록하고, 배치 대기열이 차면 `Emit`이 자리가 날 때까지 기다린다
- 이 대기의 상한은 `Options.Timeout`(기본 15초)이다. 넘기면 `Emit`이 `ErrEmitTimeout`을 돌려주고 남은 span은 끝내지 않는다. `botrecord-emit`은 종료 코드 1로 낸다

## 평가 기록 보내기

```sh
go run ./cmd/botrecord-score [-runs runs.jsonl [-bot work-bot]] < scores.jsonl
go run ./cmd/botrecord-score -outcomes < outcomes.jsonl   # 온톨로지의 collector outcome export가 쓴 판정
```

- 환경 변수는 일일 대사와 같은 `LANGFUSE_BASE_URL`, `LANGFUSE_PUBLIC_KEY`, `LANGFUSE_SECRET_KEY`
- 한 줄은 `{"trace_id":…,"name":…,"value":…}`. `trace_id` 대신 `run_id`(`bot.event_id`)를 쓰면 `-runs`에 실행 기록을 준다. 여러 봇의 실행이 섞인 파일이면 `-bot`도 준다
- 이름과 값은 `schema/bot-record.yaml`로 검사한다. 근거와 메모는 보내지 않는다
- `-outcomes`는 온톨로지의 판정을 있는 이름으로 바꿔 보낸다. 지적의 판정은 `review-bot`의 `score export`가 보내므로 건너뛴다. 맞는 이름이 없는 판정도 건너뛰고, 건너뛴 것은 `건너뜀 wrong_block 2건`처럼 수로 적는다. 모르는 `kind`와 `trace_id`가 빈 제안의 판정은 거부한다
- 입력 형식, 변환 표, 다시 보내기, 봇마다 할 일은 [설계](docs/design/score-push.md)

## 사용량 집계

```sh
go run ./cmd/botrecord-usage [-by week|day] [-since YYYY-MM-DD] [-until YYYY-MM-DD] [-json] [runs.jsonl ...]
# software-factory 저널의 12월을 날마다
go run ./cmd/sfjournal-convert -journal journal-copy.db -repository owner/name -trigger human -out runs.jsonl
go run ./cmd/botrecord-usage -by day -since 2026-12-01 -until 2026-12-31 runs.jsonl
```

```text
period    bot               runs  not_success  input_tokens  output_tokens  tokens_unknown  cost_usd  cost_unknown
2026-W52  review-bot        2     1            17000         1000           0               0.0495    1
2026-W53  software-factory  1     0            -             -              1               -         1
total                       3     1            17000         1000           1               0.0495    2
```

- 입력은 `record.Run`을 한 줄에 하나씩 적은 파일이다. `botrecord-emit -batch`에 주는 것과 같다. 파일을 주지 않으면 표준 입력을 읽는다. Langfuse와 Collector가 없어도 된다
- 기간은 실행이 시작한 때로 나누고 UTC다. `-since`와 `-until`은 그날을 포함한다
- `not_success`는 `failure`, `timeout`, `undecidable`이다. 이 실행의 토큰과 비용도 합에 들어간다
- `tokens_unknown`, `cost_unknown`은 값이 일부나 전부 빠진 실행 수다. 0이 아니면 그 줄의 합은 실제보다 작다. 아는 값이 하나도 없으면 `-`로 적는다. 모르는 비용을 단가로 추정하지 않는다
- 모델을 부르지 않은 실행은 모름이 아니라 0이다
- 루트의 값이 있으면 루트만, 없으면 단계의 합을 센다. 값을 모르는 모델 단계가 있고 루트가 아는 단계의 합보다 크지 않으면 모름이다. 저널은 비용을 모를 때도 루트에 0을 적는다
- 같은 실행(봇, 저장소, 일, 이벤트, 시작 시각이 같음)은 마지막 줄만 센다. 저널을 다시 변환해 앞 파일과 겹쳐도 두 번 더하지 않는다
- 읽지 못한 줄은 표준 오류에 적고 나머지를 더한 뒤 종료 코드 1로 끝난다. JSON에는 `invalid_lines`로 남는다

## 검증

```sh
gofmt -l .
go vet ./...
golangci-lint run
go test -race ./...
```

## 확인한 것과 못 한 것

### 확인한 것

- `record/`, `reconcile/` 단위 테스트와 `go vet`. 검사를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- `callog/`, `cmd/reconcile-daily` 단위 테스트. 가드(trace 중복 제거, 파일 없음·다른 날·깨진 줄 오류, nil을 빈 맵으로, 수집 실패 시 nil 전달, 종료 코드 1)를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- `sfjournal/`, `cmd/sfjournal-convert` 단위 테스트. 가드(읽기 전용, 경로 `?`·`#` 거부, 열·표 없음, 모르는 outcome 멈춤, 끝나지 않은 실행 제외, timeout 대응, 검사 실패 기록, 옵션 검사, 종료 코드 1)를 하나씩 빼면 테스트가 실패하는지도 확인했다. 실제 저널 세 개 복사본 변환 결과는 `docs/sf-journal-mapping.md`.
- `baseline/`, `cmd/baseline` 단위 테스트(GitHub는 가짜 서버). 가드(소진 원인 다섯, interrupted·미종료 제외, 마지막 published 선택, same·changed 분모, 빈 값 제외, 병합·닫힘 일감, 표본 없음 표기, 봇·PENDING 제외, 로그인 없는 커밋 이름 판정, 쪽 넘기기, HTTP 오류, 조회 실패 제외)를 하나씩 빼면 테스트가 실패하는지도 확인했다. 실제 저널 복사본 측정 결과는 `docs/baseline.md`.
- `langfuse/`, `reconcile/langfuse.go`, `cmd/reconcile-daily` 단위 테스트(httptest 녹화 응답). 가드(traceId 중복 제거, 끝 시각 이상 제외, 빈 페이지의 커서, 페이지 상한, 429 한 번만 재시도, 비 2xx 오류, 요청 쿼리, 인증, 평문 원격 http·키 없음 거부, `-traces-file` 동시 사용·환경 변수 없음 종료 코드 2)를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- 로컬 Langfuse에 `botrecord-emit`으로 하루 3건을 넣고 호출 기록과 대사해 일치(종료 코드 0), 호출 기록에만 1줄을 더 넣어 `mismatch calls=4 traces=3`(종료 코드 1)을 봤다. 같은 요청이 한 번 422(`Request timed out`)를 받고 다음에 200이 된 적이 있다. 이 경우 수집 실패로 보고 종료 코드 1이며 자동 재시도는 하지 않는다.
- `otelrecord/export.go`, `cmd/botrecord-emit` 단위 테스트(httptest가 protobuf 본문·헤더 수신, 400 보고, 종료 코드). 가드(스킴, 경로, 평문 원격, ServiceName, 헤더, 오류 처리기, traceparent)를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- 로컬 Collector 0.167.0(Docker)에 span 3건 송신, debug 출력에서 `bot.id`, `gen_ai.operation.name`, `execute_tool read_file` 자식 span 확인. 로컬 Langfuse에도 송신해 v2 observations로 AGENT·TOOL·GENERATION 3건과 부모 관계를 다시 읽었다. 잘못된 인증은 401로 종료 코드 1, Collector가 없으면 약 10초 뒤 종료 코드 1.
- `NewProvider`의 전송 보장(sampled 플래그 `00` 부모, `OTEL_TRACES_SAMPLER=always_off`, 대기열 4에 span 1001개, 속성 개수·길이 제한 환경 변수)과 수신한 protobuf의 이름·값·부모, 원문 키 13개 거부, 규약 이름을 두 파일에만 두는 검사, `botrecord-emit`의 `Shutdown` 시간 초과와 오류 처리기 복원 테스트. 가드를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- 로컬 Collector 0.167.0에 `botrecord-emit`을 두 번(둘째는 sampled 플래그 `00`인 `-traceparent`) 실행해 span 6개 수신, 그중 3개가 넘긴 trace ID인 것을 확인.
- `bot.config_hash`·`bot.input_source`·`bot.human_review_ms` 검사, 교정 판정(`CorrectedWithin`), 평균·중앙값·최댓값 출력의 단위 테스트(고정 데이터).
- 응답 없는 수신기에 span 3000개를 보낼 때 `Emit`의 상한, 상한 뒤 남은 span을 끝내지 않는 것, `botrecord-emit` 종료 코드 1, 숫자가 든 규약 이름 검사의 단위 테스트.
- 온톨로지 대사의 단위 테스트(고정 파일). 가드(한쪽에만 있는 봇, 수 없음과 0의 구분, 수집 실패 시 비교하지 않음, 등록 안 된 봇, 날짜·빠진 필드·`null`·음수·겹친 키 거부, 두 파일 함께, 온톨로지 파일이 없을 때 전과 같은 출력)를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- 온톨로지 API로 받는 대사의 단위 테스트(가짜 서버). 가드(서명과 호출자, 200만 받음, 날짜, 모르는 필드, 응답 상한, 잘린 응답, 리다이렉트, 평문 원격 주소, 빈 키, 옵션 조합, 키와 본문을 출력하지 않음)를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- 임시 Postgres 18.7에 붙인 온톨로지의 실제 핸들러(`DailyCounts`)에 `reconcile-daily`를 돌려 일치(종료 코드 0), `BotRun` 하나 모자람, 오늘과 2년 전(409), 다른 키(401), DB 끊김(503)을 봤다.
- `-proposed langfuse`의 단위 테스트(가짜 Langfuse). 가드(자정 경계, 기한 직전의 접수, 시계 어긋남, 두 속성이 없거나 가려진 기록, 보관 기간, 페이지 상한, 둘째 페이지 실패, 겹친 span, `filter`를 모르는 응답, 접수될 수 있는 날의 모자람, 옵션 조합)를 하나씩 빼면 테스트가 실패하는지도 확인했다. `bot-approval`의 클라이언트, 게이트, 기록기가 가짜 Langfuse에 남긴 span으로도 돌려 일치, 모자람, 속성 없음을 봤다.
- Langfuse 세션, 버전, 환경, 비용 속성의 단위 테스트(있음과 없음, 환경 이름 형식, 대사의 수가 그대로임). 가드를 하나씩 빼면 테스트가 실패하는지도 확인했다. 이름과 처리는 Langfuse 4.98.0 소스로 확인했다.
- `botrecord-emit -batch`와 정해진 trace id·span id의 단위 테스트. 두 번 보내기, 응답만 실패한 뒤 이어서 보내기, 지난 시각, 틀린 줄을 가짜 Langfuse(httptest, 4.98.0과 같은 키로 저장)로 확인했다. 가드를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- `schema/`, `langfuse/` Score 쓰기, `cmd/botrecord-score`의 단위 테스트. 같은 파일을 두 번 보내기, 바뀐 판정, 거부하는 줄 열네 가지, 일부 실패 뒤 다시 보내기를 가짜 Langfuse(httptest, 4.98.0과 같은 키로 저장)로 확인했다. 가드를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- 온톨로지 판정의 변환 표, 거부하는 줄 스무 가지, 두 번 보내기의 단위 테스트. 가드를 하나씩 빼면 테스트가 실패하는지도 확인했다. 임시 Postgres 18.7에서 온톨로지의 `outcome.Record`와 `outcome.Export`가 쓴 네 줄도 읽어 하나를 보내고 셋을 건너뛰는 것을 봤다(Langfuse는 가짜 서버).
- `usage/`, `cmd/botrecord-usage`의 단위 테스트. 루트와 단계의 겹침, 빠진 값, 부동소수점 오차, 주와 날의 경계, 겹친 실행, 틀린 줄, 실제 변환기를 거친 저널 줄을 봤다. 가드를 하나씩 빼면 테스트가 실패하는지도 확인했다.
- 30일·90일 창 경계와 `DecodeRun`의 잘못된 UTF-8·짝 없는 서로게이트 거부. 창 길이를 바꾸거나 거부를 빼면 테스트가 실패하는지도 확인했다.

### 못 한 것

- 실제 저널과 운영 기록으로 사용량 집계를 돌려 보기. 표본 기록으로만 돌렸다.
- 30일·90일 되돌림·후속 수정의 score를 Langfuse에 남기기. 수집과 판정은 `review-bot`의 `score followup --days`에 있고, 결과를 보내는 길이 없다. 호출처와 해시 계산 방법은 [설계](docs/design/correction-and-config-hash.md).
- 실제 Langfuse에서 세션, 버전, 환경, 비용이 화면에 나오는지. `bot-deploy`의 `tests/obs-live.sh`에서 `botrecord-emit` 판을 올리면 CI에서 볼 수 있다.
- 실제 Langfuse에 같은 기록을 두 번 보낸 뒤 화면의 단계와 비용이 합쳐지는 데 걸리는 시간. 테이블의 키만 4.98.0 소스로 확인했다.
- 실제 Langfuse에 Score 보내기. 요청 형식과 저장 키만 4.98.0 소스로 확인했다.
- 배포된 온톨로지와의 대사. 키 등록과 네트워크 허용은 배포 쪽 일이다.
- 실제 Langfuse에서 `proposed` 사건 세기. 속성이 metadata의 `attributes.<이름>`에 들어가고 `filter`로 고를 수 있다는 것은 4.98.0 소스로만 확인했다. 모양이 다르면 수를 내지 않고 `not_compared`가 된다.
- `-traces langfuse`는 보관 기간이 지난 날을 가려내지 않는다. 지워진 trace는 `mismatch`나 `silent`로 나온다.
- 그날 호출 기록 파일이 없으면 수집 실패로 보므로, 호출형 봇(`min_runs: 0`)만 있어 아무 일도 없는 날에도 실패가 난다. 운영 뒤 거짓 경보가 잦으면 다시 정한다.
- 저널이 WAL 모드로 쓰이는 중일 때의 읽기 전용 열기(복사본으로만 확인), 저널 자동 복사.
- 예약 실행·알림, 봇 쪽 `callog.Append` 연동, 회사 Langfuse 대사, 자체 운영 v3 지원.
- 원격 https 서버 송신, 재전송 대기열.
- 회사 Langfuse 연결. 1~9단계의 구현은 위 「저장소 나눔」의 저장소에 있다.
