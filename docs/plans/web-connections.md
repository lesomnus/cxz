# 연결: 브라우저가 어디에 붙어 있는지

상태: [허브](#허브-게이트웨이가-연결을-든다-6단계-대신-택한-길)가 Go로 구현됐다 — 카탈로그
계약, `/c/<handle>` 경로, 연결마다 서버 쪽에 든 세션. 전환 UI는 1~4단계에서 이미
있었고, 없던 것은 그 UI가 기다리던 서버 쪽이었다. 남은 것은 cxz#407에 적혀 있다.

여러 사람이 쓰는 허브는 [따로 정했다](hub.md). `web.json`에 `identity`가 있으면 이
문서의 두 가지가 달라진다: 목록은 모두에게 같지 않고 사용자마다 다르며(로그인 전에는
허브 자신 한 줄, `transport: "hub"`), 연결에 닿는 모든 요청에 세션이 필요하다.
UI는 `hub` 줄을 로그인할 곳으로만 쓰고 연결로 보여주지 않으며, 로그인·로그아웃과
노드 참여·제거 뒤에 목록을 다시 읽는다. `identity`가 없으면 아래 그대로다.

이 문서는 연결을 리소스 계약 하나로 세우고 클라이언트마다 구현하는 길을 적는다.
원격 접속 자체는 [원격 접속](../remote.md)에 이미 문서화돼 있다.

## 연결은 서버의 개념이 아니다 — 매니저에게는

이 점을 먼저 박아둔다. 단, 아래의 허브는 예외다: 게이트웨이는 연결을 **소유하고**
답한다. 그것이 이 문서가 예고해둔 이주이고(「나중에 허브가 생겨 연결을 정말로 서버가
제공하게 되면 클라이언트 코드를 바꾸지 않고 구현만 옮긴다」), cxz#407이 그 틀을 정한다.
매니저는 그대로 `Unimplemented`를 답한다 — 자기가 어떤 이름으로 불렸는지도, 어떤
origin으로 닿였는지도 모르기 때문이다. 연결은 **클라이언트가 어디에 붙을지에 대한 사실**이고,
매니저는 자기가 어떤 이름으로 불렸는지 모른다. `cxz connection ls`가 그 규칙을
그대로 보여준다 — 로컬 `settings.jsonc`를 읽고, **어떤 서버에도 접속하지 않으며**,
베어러 토큰 파일을 읽지 않고 자격증명을 표시하지 않는다.

그래서 이 계약은 서버가 제공하는 데이터가 아니라, **클라이언트가 구현하는 질문**이다.

| 클라이언트 | `ConnectionService.List`의 구현 |
| --- | --- |
| TUI/CLI | 로컬 `settings.jsonc`의 `connections` (`internal/multiclient`가 하는 일) |
| 브라우저 | `localStorage`의 메타데이터 + 자기 origin |
| 매니저 | 구현하지 않음 — `Unimplemented` |

## 지금 무엇이 문제인가

웹 클라이언트는 연결을 하나만, 그것도 암묵적으로 가진다.

- `new Connection()`은 앱 부트스트랩에서 **한 번** 생성되고 (`ts/src/app/app.tsx:18,28`),
  `baseUrl`은 기본값 `location.origin` — 즉 브라우저가 접속한 주소 그 자체다
  (`ts/src/shared/api/connection.ts`).
- `WorkspaceContext`는 `c: Connection` **단수**다 (`ts/src/app/workspace-context.tsx`).
- 저장되는 것은 없다. 클래스 주석이 정책을 적어둔다: "No credentials or conversation
  cache are persisted in localStorage. Drafts use tab-local storage." 자격증명은
  게이트웨이의 HttpOnly 세션 쿠키뿐이다.

경계 자체는 잘 그어져 있다. `Connection` 하나가 transport·store·queries·inventory·
conversations·drafts·pastes·editors·attention을 **한 덩어리로** 들고 `dispose()`로
통째로 버려진다. 생성자가 `baseUrl`, 주입 가능한 `Transport`, 업로드 경로용
`transfer`를 받으므로 두 번째 연결이 필요해질 때 바꿀 자리도 이미 있다 — 샌드박스와
스토리북이 이미 그 형태로 `Connection`을 만든다 (`inProcess`).

없는 것은 **목록과 그것을 보여줄 자리**다. direct 접속(`npm run dev`의
`localhost:5173`을 포함해)이면 연결은 정확히 하나이고, 그 하나가 읽기 전용으로
보이는 것이 맞다. 지금은 하나조차 보이지 않는다.

## 왜 리소스로 정의하고 서버는 Unimplemented인가

payday 스택은 모든 서비스를 선언하고, 그 개념을 소유하지 않는 서버는 선언을 비워두지
않고 **거절을 반환한다**. 같은 파일에 선례가 있다 (`server/lifecycle/stack.go:108-117`):

```go
// Authentication/batch administration is intentionally not exposed through the
// local operator API. No dummy tenant or fabricated user is provisioned.
func (s Layer) Tenant() resource.TenantServiceServer { return resource.UnimplementedTenantServiceServer{} }
func (s Layer) Holder() resource.HolderServiceServer { return resource.UnimplementedHolderServiceServer{} }
func (s Layer) Outbox() resource.OutboxServiceServer { return resource.UnimplementedOutboxServiceServer{} }
func (s Layer) Audit()  resource.AuditServiceServer  { return resource.UnimplementedAuditServiceServer{} }
```

그래서 "매니저도 구현을 내놔야 한다"는 것은 비용이 아니라 이 스택의 정상 동작이다.
계약이 한 곳에 있으면 TUI와 브라우저가 같은 메시지를 쓰고, 나중에 허브가 생겨
연결을 **정말로 서버가 제공**하게 되면 클라이언트 코드를 바꾸지 않고 구현만 옮긴다.

### entity로 선언한다 — 선택의 여지가 없었다

처음에는 "CRUD 없이 서비스 RPC만" 선언하려 했다. 그럴 수 없다: pd는 서비스를
**entity에서** 생성하므로, entity가 아니면 `ConnectionService`도 `resource.Server`의
접근자도 생기지 않는다. 그래서 `(payday.entity)`로 선언하고, 매니저가 쓰지 않을 ent
테이블 하나와 `domain` 번호 하나를 비용으로 받아들인다. 대신 계약이 다른 리소스와
같은 자리에 있고, 클라이언트들은 생성된 클라이언트로 읽는다.

필드 번호는 5부터 시작한다. payday는 2와 3을 테넌트와 set 자리로 예약하며, 3을
가져가면 그렇다고 말해준다 — `field 3 is the set this row is in`.

그리고 생성된 서비스는 **ext 파일이 import를 공급해야** 자기 메시지를 볼 수 있다.
RPC를 하나도 더하지 않더라도 `proto/ext/cxz/connection_svc.ext.proto`가 필요한
이유다.

## 계약

`proto/cxz/connection.proto`와 `proto/ext/cxz/connection_svc.ext.proto`.

```proto
message Connection {
  // 표시 이름. settings.jsonc의 키, 또는 브라우저가 붙인 이름.
  string name = 1;
  // 어디에 붙는지. local://, ssh://, mtls://, tcp://, unix://, 또는 브라우저의 origin.
  string target = 2;
  // 이 클라이언트의 기본 연결.
  bool is_default = 3;
  // 실제로 무엇으로 붙어 있는지: local, ssh, mtls, tcp, origin.
  string transport = 4;
  // 지울 수도 바꿀 수도 없는 연결. 브라우저가 접속해 있는 origin이 그렇다.
  bool read_only = 5;
}
service ConnectionService {
  rpc List(ConnectionListRequest) returns (ConnectionListReply);
}
```

**자격증명은 들어가지 않는다.** 토큰, 토큰 파일 경로, 인증서 경로 모두 제외한다 —
`cxz connection ls`가 지키는 규칙과 같다. 목록은 "어디에 붙어 있는지"를 말하고,
"어떻게 증명하는지"는 말하지 않는다.

### `local://`이란

엔드포인트 스킴 중 하나이고 (`ssh://`, `mtls://`, `tcp://`, `local://`,
`unix:///path` — `internal/transport/endpoint.go:134`), **이 기계에 설치된 cxz**를
뜻한다. 특별한 이유가 있다: 설치된 매니저의 소켓은 Docker 안에 있고 호스트에
노출돼 있다고 가정할 수 없다. 그래서 `local://`은 주소로 붙지 않고 클라이언트 상태
디렉터리의 **설치 기술자**를 따라간다 (`cmd/cxz/remote.go:97`):

```go
if e.Scheme == "local" {
    if e.Address != "" { state = e.Address }  // local:///다른/state = 같은 기계의 다른 설치본
    return transport.Dial(state)
}
```

상태 디렉터리가 없으면 애초에 성립하지 않는다 (`endpoint.go:260`). 목록에서 중요한
이유는 이것이다: `connections`를 설정하면 평범한 `cxz`가 **모든** 연결의 프로젝트를
한 패널에 모으므로, `local://`을 함께 적어두지 않으면 자기 설치본이 그 목록에서
사라진다 (`docs/remote.md:34`).

브라우저에는 상태 디렉터리도 Docker 소켓도 없으므로 `local://`에 대응하는 것이
없다. 브라우저에서 "내가 서비스받고 있는 설치본"은 **자기 origin**이고, 그것이
목록의 읽기 전용 첫 줄이 된다. 같은 자리, 다른 이름이다.

## 단계

1. **계약** — 위 proto 두 파일, `go tool pd gen .`과 `go tool pd gen --ts .`
   (CI가 둘 다 검사한다).
2. **서버: Unimplemented** — `server/lifecycle/stack.go`에 `Connection()` 접근자와,
   매니저가 이 개념을 갖지 않는 이유를 적은 주석.
3. **브라우저 구현** — `ts/src/shared/api/connections.ts`가 `ConnectionService`를
   **브라우저 안에서** 구현한다. 네트워크 홉은 없다. 저장은 `localStorage`에
   **메타데이터만**: 이름, origin, 마지막 사용. 자격증명은 저장하지 않는다.
   현재 origin은 항상 첫 줄이고 `read_only: true`, `is_default: true`.
4. **UI 자리** — 설정의 `Connections` 토픽. 거대한 설정 폼에 끼우지 않고 자기 페이지로
   렌더한다: 연결은 설정이 아니라 읽는 것이라 폼이 아니라 표이고, 그 페이지에는
   `settings.json` 편집기도 없다. `WorkspaceContext`의 단수 `c: Connection`은 그대로
   두고 목록은 표시 전용이다. 여러 연결을 **동시에 집계**하는 것(지금 TUI가 하는 일)은
   `Connection` 인스턴스 N개가 필요해 범위가 다르다.
5. **TUI/CLI 구현** — `internal/multiclient`가 이미 가진 데이터를 같은 계약으로.
   당장 필요하지 않지만, 계약이 한 곳에 있다는 것을 증명한다.
6. **게이트웨이 origin** — 브라우저가 서로 다른 설치본에 직접 붙으려면 게이트웨이를
   고쳐야 한다. 지금은 단일 origin만 신뢰한다 (`internal/webui/server.go:141-146`:
   `r.Host`가 다르거나 `Origin` 헤더가 설정값과 다르면 403). 필요한 것:
   - 허용 origin 목록과 CORS 프리플라이트. Connect는 `Connect-Protocol-Version`,
     `Connect-Timeout-Ms` 같은 헤더를 쓰므로 `Allow-Headers`와 트레일러용
     `Expose-Headers`까지.
   - 자격증명 운반. 두 모양이 있다:
     - **cross-site 쿠키**: `SameSite=Strict`(`server.go:247`)를 `None; Secure`로
       바꾸고 `stream-fetch.ts:14`의 `credentials`를 `include`로. HttpOnly가 남으니
       XSS가 토큰을 읽지 못하지만, `Strict`가 공짜로 막아주던 CSRF 표면이 생긴다.
     - **연결별 Bearer 토큰**: `Authorization` 헤더로 보내고 탭 메모리에만 둔다.
       쿠키 정책을 건드리지 않고 CSRF 문제도 생기지 않는다. 대신 탭이 열려 있는
       동안 토큰이 JS 메모리에 있다.

     다중 origin이라면 **Bearer** 쪽을 권한다.
   - 에디터/터미널 WebSocket과 첨부 프록시도 같은 origin 검사를 지나므로 함께.

1~4가 한 PR이다. 5와 6은 각각 따로이며, 6은 보안 표면을 넓히는 결정이라 그 자체로
판단한다.

## 허브: 게이트웨이가 연결을 든다 (6단계 대신 택한 길)

6단계(브라우저가 각 게이트웨이에 직접)는 CORS·Bearer로 보안 표면을 넓히고, 연결별
자격증명을 브라우저가 들어야 한다. 대신 **게이트웨이가 클라이언트 쪽 부품이 되어
연결을 든다.** TUI가 `settings.jsonc`의 연결들을 묶어 보여주듯이, 허브 게이트웨이가
여러 설치본을 연결로 묶어 한 origin으로 보여준다. 매니저는 그대로 설치본마다 하나이고
연결을 모른다. 원격 쪽 게이트웨이(사내 k8s의 web 컨테이너 등)도 바뀌지 않는다.

```
브라우저 ──> 허브 (한 origin) ──/c/@dev/──> 로컬 게이트웨이 ──> 로컬 매니저
                              └─/c/@k8s/──> k8s 게이트웨이  ──> k8s 매니저
```

### 계약

- **경로.** 연결의 게이트웨이 경로 `P`에는 `/c/@alias` 또는 `/c/<UUID>`를 앞에 붙인다.
  `/c/@k8s/cxz.ProjectService/List`, `/c/@k8s/rpc-stream/cxz.SessionService/Events`,
  `/c/@k8s/terminal/<project>?…`, `/c/@k8s/auth/status`. 게이트웨이가 받는 모든
  경로(Connect, `rpc-stream`, 터미널·로그인·에디터 WebSocket, 첨부, `auth`)가 같은
  규칙이다. 그래서 UI의 연결 하나는 `baseUrl = origin + "/c/" + name`인
  `Connection` 하나다.
- **이름.** 소문자·숫자·`-`, 1~40자(`^[a-z0-9][a-z0-9-]{0,39}$`). 경로에 그대로 들어간다.
- **접두어 없는 경로**는 기본 연결(목록의 첫째)이다. 연결을 모르는 UI는 그대로 동작한다.
- **목록.** `ConnectionService.List`는 허브가 답한다. 어느 연결을 거쳐 물어도
  (`/cxz.ConnectionService/List`, `/c/@NAME/cxz.ConnectionService/List`) 같은 답이다.

  ```json
  {"items": [
    {"name": "dev", "target": "http://127.0.0.1:7350", "transport": "gateway", "isDefault": true,  "readOnly": true},
    {"name": "k8s", "target": "https://alice.cxz.example", "transport": "gateway", "isDefault": false, "readOnly": true}
  ]}
  ```

  `target`은 그 연결이 닿는 설치본의 게이트웨이(표시용)이고, 경로는 `name`에서
  나온다. `transport: "gateway"`는 "허브를 거쳐"라는 뜻이다. 목록은 허브 설정이 정하므로
  모두 `readOnly`다. 브라우저 `localStorage` 구현(3단계)은 허브가 없는 origin,
  즉 연결이 자기 자신 하나인 경우의 답으로 남는다.
- **세션.** 연결의 게이트웨이 세션(쿠키)은 **허브가 서버 쪽에 든다.** 브라우저에는
  가지 않는다. 두 게이트웨이의 쿠키가 모두 `__Host-cxz`(Path=/ 강제)라서 한 origin
  안에서 둘을 나눠 둘 수 없기도 하다. `/c/@NAME/auth/status`가 허브의 세션을 확인하고
  없거나 만료됐으면 그 연결의 토큰으로 로그인한다. `/c/@NAME/auth/logout`은 그
  연결의 세션만 버린다. 연결마다 `Payday-Identity`가 따로라서 UI의 읽기 캐시가
  섞이지 않는다.
- **보안.** 허브는 자기 origin의 요청만 받는다(loopback, `Origin`이 자기 자신,
  `Sec-Fetch-Site`가 cross-site가 아님). 자격증명(토큰 파일, 게이트웨이 세션)은
  허브 프로세스 밖으로 나가지 않는다 -- "자격증명은 영속하지 않는다"(브라우저 쪽)와
  같은 원칙이다.

### 구현 상태

- **개발 서버**(`ts/scripts/web-hub.mjs`, `web-dev.mjs`): 구현됨.
  `CXZ_WEB_CONNECTIONS`가 가리키는 파일로 연결을 정한다.

  ```json
  {"connections": [
    {"name": "dev", "config": "/home/me/.local/state/cxz/web-installation.json"},
    {"name": "k8s", "config": "k8s/web.json"}
  ]}
  ```

  각 `config`는 `cxz web` 설정(`origin`, `access_token_file`)이고, 상대 경로는 이
  파일 기준이다. 없으면 지금처럼 게이트웨이 하나가 `dev`라는 연결 하나다.
  `ConnectionService.List`는 Connect JSON으로만 답한다(UI가 쓰는 형식).
  `/auth/methods`에는 토큰만 있다고 답한다. 여러 사람이 쓰는 허브(제공자 로그인,
  사용자, 노드)는 흉내 내지 않는다.
- **게이트웨이(Go)**: 구현됨 (cxz#412, cxz#414).
  - 카탈로그는 `internal/connectioncatalog`의 한 contract다. `Origin`이 자기 자신
    한 줄을, `Hub`가 거기에 앞에 세운 연결들을 더한다. 라우팅과 `List`가 **같은
    답**을 읽으므로, 브라우저에 제시된 핸들은 반드시 풀리는 핸들이다.
  - `scopeConnection`이 `/c/<handle>`을 떼어낸다. 인증 **바깥**에서 도는데, origin
    검사와 카탈로그 응답이 경로를 비교하기 때문이다 — 어느 연결을 거쳐 물어도 같은
    목록이어야 한다. 이 게이트웨이가 모르는 핸들은 그대로 통과해 앱 셸에 닿는다.
  - 연결마다 `httputil.ReverseProxy` 하나. 브라우저 쿠키를 지우고 여기 둔 세션을
    올려보내며, 업스트림의 `Set-Cookie`를 가로채 응답에서 지운다. `Payday-Identity`는
    흘려보낸다 — 그것이 연결마다 읽기 캐시를 나눈다.
  - 연결에 닿으려면 **이 게이트웨이의 세션이 먼저** 있어야 한다. 그리고 브라우저는
    연결에 사인인하지 않는다(접두어 뒤의 `/auth/login`은 없다). 그건 게이트웨이의
    일이고, 브라우저가 받지 않는 토큰으로 한다.
  - 닿지 못한 연결에는 허브가 직접 답하고, 이유를 `Cxz-Connection-State`로 말한다
    (cxz#408). `detached`(503, `Retry-After`)는 다이얼인하는 연결에 지금 붙은
    게이트웨이가 없다는 **상태**이고, 왕복을 시도하지 않고 바로 답한다.
    `unreachable`(502)은 물었는데 답이 없는 것이다. 원격이 준 응답에서는 이 헤더를
    지운다 — 상태 코드만으로는 원격 자신의 503과 구별되지 않는다. 카탈로그에는 넣지
    않는다: 목록은 로그인 전에 답하는 순수한 목록이다.
  - 설정은 `web.json`의 `connections: [{name, id, origin, access_token_file}]`.
    컨테이너는 호스트 경로를 볼 수 없으므로, 설치 과정이 토큰을 마운트하고 그 자리를
    가리키는 파일을 **생성해** `--connections-file`로 넘긴다
    (`webconfig.WriteConnections`). TUI의 `settings.jsonc` `connections`와는 따로
    둔다 — 그쪽은 relay 주소·relay 토큰이라 웹과 다르다.
- **UI**: 이미 있었다. `ts/src/app/app.tsx`의 `App`이 `route.connection`을
  `resolveConnection`으로 풀고, `Installation`을 연결 id로 key해서 그 연결의
  `baseUrl`로 `Connection`을 만든다. 합치지 않고 **전환**한다. `detached`인 연결은
  오류 대신 기다리는 화면을 보여주며 스스로 다시 묻고, 붙으면 그대로 들어간다
  ([동작](../web.md#connections-behind-a-hub)).

## 지켜야 할 것

- **자격증명은 영속하지 않는다.** `localStorage`에 들어가는 것은 이름과 origin뿐이다.
  `localStorage`와 OPFS는 XSS에 대해 동등하게 노출되므로 OPFS가 더 안전하지 않다 —
  차이는 크기와 스트리밍이고, 연결 목록은 몇 줄이라 OPFS는 과잉이다. 오프라인 대화
  캐시를 하기로 정하는 날 꺼내면 된다.
- **목록은 비밀을 말하지 않는다.** 토큰 파일 경로도 포함하지 않는다.
- **direct는 하나다.** 자기 origin 연결은 지울 수 없고, 그것이 유일한 연결일 수 있다.

## 어떻게 확인할 것인가

- 브라우저 구현의 단위 테스트: 빈 `localStorage`에서 목록이 자기 origin 한 줄이고
  `read_only`인지, 추가한 연결이 메타데이터만 담는지, 저장된 값에 토큰처럼 보이는
  것이 없는지.
- 스토리북/`test:browser`: 연결이 하나일 때 목록이 한 줄이고 삭제 수단이 없는지.
- 매니저: `ConnectionService.List`가 `Unimplemented`를 반환하는지. 그것이 계약이다.
- 게이트웨이(`internal/webui`): 접두어 있는 카탈로그 요청과 없는 요청이 **같은
  바이트**를 답하는지, 접두어 뒤에서도 사인인이 걸리는지, 모르는 핸들이 그대로
  통과하는지.
- 허브(실제 업스트림 게이트웨이를 띄워서): 토큰이 업스트림에만 가는지, 브라우저
  세션이 업스트림에 **안** 가는지, 업스트림 쿠키가 브라우저에 **안** 가는지, 두 번째
  status가 세션을 재사용하는지, 연결 로그아웃이 허브 세션을 남기는지, 인증 없이
  연결에 닿지 못하는지, 카탈로그가 토큰 경로를 새지 않는지, identity를 보고하지 않는
  두 연결이 서로 다른 읽기 캐시를 받는지.
- 설치: 생성된 연결 파일이 토큰 경로를 마운트 자리로 바꿔 쓰는지, 그 파일에 토큰이나
  호스트 경로가 들어가지 않는지, 앞에 세울 것이 없을 때 파일을 남기지 않는지.

남은 것: 브라우저가 연결 둘을 전환하는 e2e. 지금 허브 계약은 Go 쪽에서만 검증된다.
