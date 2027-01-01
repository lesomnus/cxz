import type { LanguagePack } from "#src/shared/i18n/i18n.ts";
export const messages = {
  "Log period (local time)": "로그 기간 (현지 시간)",
  "Log start date": "로그 시작일",
  "Log end date": "로그 종료일",
  From: "시작일",
  Through: "종료일",
  "Background task elapsed time": "백그라운드 작업 경과시간",
  "Background task duration unavailable": "백그라운드 작업시간을 알 수 없음",
  "Created memories": "생성된 메모리",
  "No memories were created in this range.":
    "이 구간에 생성된 메모리가 없습니다.",
  "Created tasks": "생성된 Task",
  "No Tasks were created in this range.": "이 구간에 생성된 Task가 없습니다.",
  "Task information is unavailable.": "Task 정보를 가져올 수 없습니다.",
  "Only the loaded conversation range is shown.":
    "불러온 대화 구간만 표시합니다.",
  Step: "단계",
  Exception: "예외 종류",
  Line: "줄",
  Column: "열",
  Memory: "메모리",
  Task: "작업",
  Path: "경로",
  "Auth binding": "인증 바인딩",
  RPC: "RPC",
  HTTP: "HTTP",
  Runtime: "실행 환경",
  Client: "클라이언트",
  "Read {resource}": "{resource} 조회",
  "List {resource}": "{resource} 목록 조회",
  "Watch {resource}": "{resource} 구독",
  "Create {resource}": "{resource} 생성",
  "Update {resource}": "{resource} 수정",
  "Delete {resource}": "{resource} 삭제",
  "Start {resource}": "{resource} 시작",
  "Stop {resource}": "{resource} 중지",
  "Restart {resource}": "{resource} 재시작",
  "Fork {resource}": "{resource} 포크",
  "Merge {resource}": "{resource} 병합",
  "Read {resource} usage": "{resource} 사용량 조회",
  "Watch {resource} changes": "{resource} 변경 구독",
  "Compare {resource} revisions": "{resource} 리비전 비교",
  "List {resource} revisions": "{resource} 리비전 목록 조회",
  "Read conversation": "대화 조회",
  "Watch conversation history": "대화 기록 구독",
  "Watch conversation": "대화 구독",
  "Send message": "메시지 전송",
  "Project runtime": "프로젝트 실행 상태",
  "Watch resource inventory": "리소스 목록 구독",
  "Monitor resource": "리소스 상태 확인",
  "Run JavaScript": "JavaScript 실행",
  "Unhandled asynchronous operation": "처리되지 않은 비동기 작업",
  "Client operation": "클라이언트 작업",
  "Connect editor": "에디터 연결",
  "Open terminal": "터미널 연결",
  "HTTP request": "HTTP 요청",
  "Provider login": "에이전트 로그인",
  Service: "서비스",
  "RPC method": "RPC 메서드",
  "HTTP method": "HTTP 메서드",
  "HTTP status": "HTTP 상태",
  "Close code": "연결 종료 코드",
  "Target kind": "대상 종류",
  "Target ID": "대상 ID",
  Kind: "종류",
  Operation: "작업",
  Diagram: "다이어그램",
  Source: "원문",
  "View diagram": "다이어그램 보기",
  "Expand code block": "코드블록 가로 확장",
  "Restore code block width": "코드블록 너비 복원",
  "View source": "원문 보기",
  "Mermaid diagram": "Mermaid 다이어그램",
  "Rendering diagram…": "다이어그램 그리는 중…",
  "Unable to render this Mermaid diagram. Showing source.":
    "Mermaid 다이어그램을 그릴 수 없어 원문을 표시합니다.",
  Text: "텍스트",
  "Pasted text": "붙여넣은 텍스트",
  "Image attachment": "첨부 이미지",
  "Image preview": "이미지 미리보기",
  "Image zoom": "이미지 배율",
  "Loading image…": "이미지 불러오는 중…",
  "The image could not be loaded.": "이미지를 불러오지 못했습니다.",
  "Drag to move the image when zoomed in.":
    "확대된 이미지를 드래그하여 이동할 수 있습니다.",
  "Send pasted content as": "붙여넣은 내용 전송 방식",
  "Editor options": "입력창 설정",
  "Show control characters": "제어문자 표시",
  "Disable project collapse": "프로젝트 접기 비활성화",
  "Enable project collapse": "프로젝트 접기 활성화",
  "Word wrap": "자동 줄바꿈",

  Logs: "로그",
  "Diagnostics observed by this browser": "이 브라우저에서 관측한 진단 기록",
  "Live updates": "실시간 갱신",
  "Download filtered logs": "검색한 로그 다운로드",
  "Clear logs": "로그 전체 삭제",
  "Search logs": "로그 검색",
  "Log level": "로그 레벨",
  "Log category": "로그 분류",
  "All projects": "모든 프로젝트",
  Category: "분류",
  "Loading more logs…": "로그 추가 로딩 중…",
  "All levels": "모든 레벨",
  "All categories": "모든 분류",
  "Connection URL": "연결 URL",
  "Project UUID": "프로젝트 UUID",
  "Session UUID": "세션 UUID",
  "Memory only": "메모리에만 저장",
  "{count} matching records": "검색 결과 {count}건",
  "Persistent log storage is unavailable. These logs are kept in this tab and disappear on reload (up to 2 MiB).":
    "로그를 브라우저 저장소에 저장할 수 없습니다. 최대 2 MiB를 현재 탭의 메모리에 보관하며 새로고침하면 사라집니다.",
  "Client logs": "클라이언트 로그",
  "Log details": "로그 상세 정보",
  "Log ID": "로그 ID",
  "Tab ID": "탭 ID",
  "Client version": "클라이언트 버전",
  Time: "시각",
  Level: "레벨",
  "No matching logs": "검색된 로그가 없습니다",
  Previous: "이전",
  "Canonical UUID used to identify this project across APIs and links.":
    "API 호출과 링크에서 프로젝트를 식별하는 UUID입니다.",

  "Stop the project container and its sessions.":
    "프로젝트 컨테이너와 세션을 중지합니다.",
  "Stop project": "프로젝트 중지",
  "Stops the project container and all its sessions. Conversation history, files and accounts are retained.":
    "프로젝트 컨테이너와 모든 세션을 중지합니다. 대화 기록, 파일 및 계정은 보존됩니다.",
  "The project remains listed and can be started again.":
    "프로젝트는 목록에 유지되며 다시 시작할 수 있습니다.",

  "Erase this project and its owned data permanently.":
    "이 프로젝트와 소유 데이터를 영구 삭제합니다.",
  "Permanently deletes this project, its sessions, conversation history, shared memory and owned resources. This cannot be undone.":
    "이 프로젝트의 세션, 대화 기록, 공유 메모리 및 소유 리소스를 영구 삭제합니다. 이 작업은 되돌릴 수 없습니다.",
  "Workspace source files and shared accounts are preserved.":
    "워크스페이스 원본 파일과 공용 계정은 보존됩니다.",
  "Project changed. Close this dialog and try again.":
    "프로젝트가 변경되었습니다. 이 대화상자를 닫고 다시 시도하세요.",
  "Project removal was not confirmed by the server.":
    "서버에서 프로젝트 삭제를 확인하지 못했습니다.",

  "Project ID": "프로젝트 ID",
  Listed: "목록 표시",
  Deleted: "삭제 시각",

  "Display name must be nonempty, at most 200 bytes and contain no control whitespace.":
    "표시 이름은 비어 있지 않아야 하며, 제어 공백 없이 최대 200바이트까지 입력할 수 있습니다.",
  "Project version is unavailable. Refresh and try again.":
    "프로젝트 버전을 확인할 수 없습니다. 새로고침 후 다시 시도하세요.",

  Account: "계정",
  "Project workspace": "프로젝트 워크스페이스",
  "Project toolbar": "프로젝트 툴바",
  "Select project": "프로젝트 선택",
  "Project scroll": "프로젝트 스크롤",
  "Project sessions": "프로젝트 세션",
  "Project unavailable": "프로젝트를 사용할 수 없습니다",
  "Loading sessions…": "세션 불러오는 중…",
  Status: "상태",
  "Background tasks": "백그라운드 작업",
  "Search current conversation": "현재 대화 검색",
  "Search tasks": "작업 검색",
  "Search memories": "메모리 검색",
  "This message is no longer available in retained history.":
    "보존된 기록에서 이 메시지를 더 이상 찾을 수 없습니다.",
  "Cannot open message: {error}": "메시지를 열 수 없습니다: {error}",
  "Search this conversation": "이 대화에서 검색",
  "Close search": "검색 닫기",
  "Search options": "검색 옵션",
  "Match case": "대소문자 구분",
  "Match whole word": "단어 단위 일치",
  "Use regular expression": "정규식 사용",
  "Invalid regular expression": "유효하지 않은 정규식",
  "Searching…": "검색 중…",
  "Result {current} of {count}": "검색 결과 {count}개 중 {current}번째",
  "Search results": "검색 결과",
  "Session history is still being indexed.": "세션 기록을 아직 색인 중입니다.",
  "Load more results": "검색 결과 더 보기",

  Profile: "프로필",
  "Search {label}": "{label} 검색",
  "No matches": "검색 결과 없음",
  "Background job status unavailable": "백그라운드 작업 상태를 확인할 수 없음",
  "{count} active background job": "활성 백그라운드 작업 {count}개",
  "{count} active background jobs": "활성 백그라운드 작업 {count}개",
  "Task details": "작업 상세",
  "Resize task details": "작업 상세 영역 크기 조절",
  "{count} tasks performed": "{count}개의 작업이 진행됨",
  "{count} task performed": "{count}개의 작업이 진행됨",
  "{count}+ tasks performed": "{count}개 이상의 작업이 진행됨",
  "Load earlier tasks": "이전 작업 불러오기",
  "View details": "자세히 보기",
  "Tasks between responses": "대화 응답 사이의 작업",
  Tasks: "작업",
  Error: "오류",
  "Request failed": "요청에 실패했습니다",
  "No automatic retry": "자동 재시도 없음",
  "Retrying…": "재시도 중…",
  "Force local recognition": "로컬 인식 강제",
  "Require speech recognition on this device.":
    "이 기기에서 음성을 인식하도록 강제합니다.",
  "Requires browser support and an installed language pack. If unavailable, voice input stops instead of using a cloud service.":
    "브라우저 지원과 설치된 언어팩이 필요합니다. 사용할 수 없으면 클라우드로 전환하지 않고 음성 입력을 중지합니다.",
  "This browser cannot force local speech recognition. Turn off local recognition or use a supported browser.":
    "이 브라우저에서는 로컬 음성 인식을 강제할 수 없습니다. 로컬 인식을 끄거나 지원되는 브라우저를 사용하세요.",
  "Local recognition is unavailable for this language. Install its browser language pack or turn off local recognition.":
    "이 언어의 로컬 인식을 사용할 수 없습니다. 브라우저 언어팩을 설치하거나 로컬 인식을 끄세요.",

  "Voice language": "음성 인식 언어",
  "Use your browser's language by default, or choose a recognition language.":
    "기본으로 브라우저의 언어를 사용하거나 음성 인식 언어를 선택하세요.",
  "Browser language": "브라우저 언어",
  "Stop voice input before changing the language.":
    "언어를 변경하려면 음성 입력을 먼저 중지하세요.",
  "Audio visualization is unavailable. Voice input is still active.":
    "음파 시각화를 사용할 수 없습니다. 음성 입력은 계속 진행됩니다.",
  "Cannot save voice language: {error}":
    "음성 인식 언어를 저장할 수 없습니다: {error}",
  "{name}: Enter a valid language tag.":
    "{name}: 유효한 언어 태그를 입력하세요.",
  "Voice input": "음성 입력",
  "Stop voice input": "음성 입력 중지",
  "Voice input is not supported in this browser. Use HTTPS or localhost in a supported browser.":
    "이 브라우저에서는 음성 입력을 지원하지 않습니다. 지원되는 브라우저에서 HTTPS 또는 localhost로 접속하세요.",
  "Microphone access was denied. Allow it in your browser settings.":
    "마이크 접근이 거부되었습니다. 브라우저 설정에서 허용하세요.",
  "No microphone is available.": "사용 가능한 마이크가 없습니다.",
  "No speech detected. Try again.":
    "음성이 감지되지 않았습니다. 다시 시도하세요.",
  "The browser's speech recognition service is unavailable or unreachable. Microphone permission alone does not enable it.":
    "브라우저의 음성 인식 서비스를 사용할 수 없거나 연결하지 못했습니다. 마이크 권한만으로 인식 서비스가 활성화되지는 않습니다.",
  "This browser does not allow its speech recognition service. Check browser settings or use another supported browser.":
    "브라우저가 음성 인식 서비스를 허용하지 않습니다. 브라우저 설정을 확인하거나 지원되는 다른 브라우저를 사용하세요.",
  "The browser's speech recognition service does not support the selected language.":
    "브라우저의 음성 인식 서비스가 선택된 언어를 지원하지 않습니다.",
  "The browser interrupted voice input. Try again.":
    "브라우저가 음성 입력을 중단했습니다. 다시 시도하세요.",
  "Voice input could not start. See the browser error below.":
    "음성 입력을 시작하지 못했습니다. 아래 브라우저 오류를 확인하세요.",
  "Starting voice input…": "음성 입력을 시작하는 중…",
  "Finishing voice input…": "음성 입력을 마무리하는 중…",
  "Listening…": "듣는 중…",
  "Terminal {number}": "터미널 {number}",
  "Terminal tabs": "터미널 탭",
  "New terminal": "새 터미널",
  "Terminal layout": "터미널 배치",
  "Split right": "오른쪽으로 분할",
  "Split down": "아래로 분할",
  "Move to next pane": "다음 영역으로 이동",
  "Resize terminal": "터미널 크기 조절",
  "Resize panes": "분할 크기 조절",
  "Resize workspace editor": "워크스페이스 에디터 크기 조절",
  "Resize file explorer": "파일 탐색기 크기 조절",
  "Resize file preview": "파일 미리보기 크기 조절",
  "Terminal settings": "터미널 설정",
  "Copy on selection": "선택 시 복사",
  "Automatically copy selected terminal text.":
    "선택한 터미널 텍스트를 자동으로 복사합니다.",
  "Dragging copies the final selection when you release the pointer. A notice confirms when clipboard access succeeds.":
    "드래그를 놓으면 최종 선택 내용을 복사합니다. 클립보드 복사에 성공하면 안내가 표시됩니다.",
  "Appearance, language, and terminal behavior for this browser.":
    "이 브라우저의 테마, 언어 및 터미널 동작을 설정합니다.",
  Copied: "복사됨",
  "Copy failed": "복사 실패",
  "Clipboard access failed. Use the terminal context menu to copy.":
    "클립보드에 접근하지 못했습니다. 터미널 우클릭 메뉴에서 복사하세요.",
  "Upload files": "파일 업로드",
  "Drop files or folders here": "파일이나 폴더를 여기에 놓으세요",
  "Upload folder": "폴더 업로드",
  Attachment: "첨부 파일",
  "Uploading…": "업로드 중…",
  "Upload failed.": "업로드 실패",
  "Upload cancelled.": "업로드가 취소되었습니다.",
  "Retry upload": "업로드 재시도",
  "Files are limited to 1 GiB.": "파일은 1 GiB까지 업로드할 수 있습니다.",
  "Folders are limited to 10,000 entries.":
    "폴더는 항목 10,000개까지 업로드할 수 있습니다.",
  "Invalid upload filename.": "올바르지 않은 업로드 파일명입니다.",
  "Duplicate upload filename.": "중복된 업로드 파일명입니다.",
  "Wait for uploads to finish, or remove the failed chip.":
    "업로드 완료를 기다리거나 실패한 chip을 지워주세요.",
  "Expand question": "질문 확대",
  "Collapse question": "질문 축소",
  Controls: "상태 관리",
  Stop: "정지",
  Resume: "재개",
  "Restart session": "세션 재시작",
  Restart: "재시작",
  "Erase session": "세션 영구 삭제",
  "Erase sessions": "세션 영구 삭제",
  Purge: "영구 삭제",
  "Session details": "세션 상세 정보",
  Cancel: "취소",
  "Confirm cancel": "취소 확인",
  "Working…": "처리 중…",
  "Select all sessions": "모든 세션 선택",
  "Select all projects": "모든 프로젝트 선택",
  "Select {name}": "{name} 선택",
  State: "상태",
  Alias: "별칭",
  Project: "프로젝트",
  Icon: "아이콘",
  None: "없음",
  subagent: "서브에이전트",
  "Subagent {name}": "{name} 서브에이전트",
  "{count} message": "메시지 {count}개",
  "{count} messages": "메시지 {count}개",
  "{count} step": "단계 {count}개",
  "{count} steps": "단계 {count}개",
  "Project icon preview": "프로젝트 아이콘 미리보기",
  Workspace: "워크스페이스",
  "Runtime ID": "런타임 ID",
  "Run ID": "실행 ID",
  "Provider session ID": "에이전트 세션 ID",
  "Permission mode": "권한 모드",
  "Permissions: {mode}": "권한: {mode}",
  Ask: "직접 확인",
  "Full control": "모두 허용",
  "Allow full control": "모두 허용하기",
  "Saved mode: {mode}": "저장된 모드: {mode}",
  "You allow or deny each request": "요청마다 직접 허용하거나 거절합니다",
  "Requests are approved automatically": "요청을 자동으로 승인합니다",
  "The permission mode change was not confirmed.":
    "권한 모드가 바뀌었는지 확인하지 못했습니다.",
  "Could not confirm the change. The session keeps its saved mode; check it before retrying.":
    "변경을 확인하지 못했습니다. 세션은 저장된 모드를 그대로 씁니다. 다시 시도하기 전에 저장된 모드를 확인하세요.",
  "Applies to this session only. The policy is saved with the session and stays in force while every client is closed.":
    "이 세션에만 적용됩니다. 정책은 세션과 함께 저장되며, 모든 클라이언트를 닫아도 계속 적용됩니다.",
  "The permission mode can only be changed while the session is running. Start or resume it first.":
    "권한 모드는 세션이 실행 중일 때만 바꿀 수 있습니다. 먼저 세션을 시작하거나 재개하세요.",
  "Tool, command, file and permission requests are approved without asking you, including any that are waiting now. A decision already sent cannot be taken back.":
    "도구, 명령, 파일, 권한 요청을 묻지 않고 승인합니다. 지금 기다리는 요청도 포함됩니다. 이미 보낸 결정은 되돌릴 수 없습니다.",
  "Questions and unknown request types always need a person, in either mode. The agent's own sandbox settings do not change.":
    "질문과 알 수 없는 종류의 요청은 어느 모드에서든 항상 사람이 답해야 합니다. 에이전트 자체의 샌드박스 설정은 바뀌지 않습니다.",
  "Last event": "마지막 이벤트",
  "Pending approvals": "대기 중인 승인",
  "Remaining usage": "남은 사용량",
  "Usage reset": "사용량 초기화",
  Context: "컨텍스트",
  Created: "생성 시각",
  Updated: "수정 시각",
  "Session login is unavailable.": "이 세션에서는 로그인할 수 없습니다.",
  "Stop the current turn before logging in again.":
    "재로그인하기 전에 진행 중인 대화를 정지하세요.",
  "Claude account login": "Claude 계정 로그인",
  "Claude account authentication expired. Log in again to resume this session.":
    "Claude 계정 인증이 만료되었습니다. 재로그인하면 세션이 재개됩니다.",
  "Account {account} is not logged in. Log in on its account page (for Claude, with a token that claude setup-token makes), then start the session again.":
    "{account} 계정이 로그인되어 있지 않습니다. 계정 페이지에서 로그인한 다음(Claude는 claude setup-token으로 만든 토큰을 저장) 세션을 다시 시작하세요.",
  Login: "로그인",
  Token: "토큰",
  "Save token": "토큰 저장",
  "Once for the account": "계정에 한 번",
  "For each session": "세션마다",
  "You save one token made with claude setup-token, and every session of this account uses it. The agent in a session can read it, and it stays valid for a year.":
    "claude setup-token으로 만든 토큰을 한 번 저장하면 이 계정의 모든 세션이 사용합니다. 세션 안의 에이전트는 이 토큰을 읽을 수 있고, 토큰은 1년 동안 유효합니다.",
  "You log in for each session. Prefer this for repositories you do not trust.":
    "세션마다 로그인합니다. 신뢰하지 않는 저장소에는 이 방식을 권장합니다.",
  "Log in for each session": "세션마다 로그인으로 변경",
  "Log in once for the account": "계정에 한 번 로그인으로 변경",
  "Change login": "로그인 방식 변경",
  "Replace token": "토큰 교체",
  "Token set, added on": "토큰 저장됨, 추가한 날짜:",
  "The token kept for this account is removed here, and each session asks for a login of its own when it next starts. Running sessions keep the token until they are restarted, and Anthropic still accepts it.":
    "이 계정에 저장된 토큰을 여기서 삭제하고, 각 세션은 다음에 시작할 때 따로 로그인을 요구합니다. 실행 중인 세션은 재시작할 때까지 토큰을 계속 가지며, Anthropic은 그 토큰을 여전히 받아들입니다.",
  "You save one token made with claude setup-token, and the sessions of this account use it from their next start. The agent in a session can read it, and it stays valid for a year. Prefer a login for each session for repositories you do not trust.":
    "claude setup-token으로 만든 토큰을 한 번 저장하면 이 계정의 세션이 다음 시작부터 사용합니다. 세션 안의 에이전트는 이 토큰을 읽을 수 있고, 토큰은 1년 동안 유효합니다. 신뢰하지 않는 저장소에는 세션마다 로그인하는 방식을 권장합니다.",
  "Running sessions keep this token until they are restarted, and Anthropic still accepts it.":
    "실행 중인 세션은 재시작할 때까지 이 토큰을 계속 가지며, Anthropic은 이 토큰을 여전히 받아들입니다.",
  "The Manager did not change the account. Update it.":
    "Manager가 계정을 변경하지 않았습니다. Manager를 업데이트하세요.",
  "Claude refused the login of account {account}. Log in again on its account page, then restart this session.":
    "Claude가 {account} 계정의 로그인을 거부했습니다. 계정 페이지에서 다시 로그인한 다음 이 세션을 재시작하세요.",
  "Open account": "계정 열기",
  "Log in again": "재로그인",
  "Session run changed. Open the menu again.":
    "세션 실행이 변경되었습니다. 메뉴를 다시 여세요.",
  "Active work stops and pending approvals are cleared. Conversation history, login and permission policy are retained.":
    "진행 중인 작업이 중지되고 대기 중인 승인이 해제됩니다. 대화 기록, 로그인 및 권한 정책은 유지됩니다.",
  "This restarts the agent; it does not recreate the project container.":
    "에이전트를 재시작합니다. 프로젝트 컨테이너는 재생성하지 않습니다.",
  "Permanently deletes this session and its stored data. This cannot be undone.":
    "이 세션과 저장된 데이터를 영구 삭제합니다. 이 작업은 되돌릴 수 없습니다.",
  "{files} files · {bytes} bytes": "파일 {files}개 · {bytes}바이트",
  "{size} bytes": "{size}바이트",
  "Size unavailable": "크기 확인 불가",
  "Retained: {items}": "유지되는 항목: {items}",
  "Action failed. Check session status before retrying.":
    "작업에 실패했습니다. 다시 시도하기 전에 세션 상태를 확인하세요.",
  "Command suggestions": "명령어 제안",
  "Choose the provider model": "에이전트 모델 선택",
  "Choose the reasoning effort": "추론 강도 선택",
  "Compact the current context": "현재 컨텍스트 압축",
  "Inspect the current context": "현재 컨텍스트 확인",
  "Use the default model": "기본 모델 사용",
  "Set reasoning effort to {effort}": "추론 강도를 {effort}로 변경",
  "Stop response": "응답 정지",
  "Memory calls": "메모리 호출",
  "Task calls": "작업 API 호출",
  "Response elapsed time": "응답 경과 시간",
  "Repeat within 3 seconds to stop": "3초 이내 한 번 더 누르면 정지",
  "Click twice or press Esc twice within 3 seconds":
    "3초 이내 두 번 클릭하거나 Esc 두 번",
  "Provider rejected the interrupt": "에이전트가 중단 요청을 거부했습니다",
  "(path not reported)": "(경로 미제공)",
  "Waiting for this connection": "연결을 기다리는 중",
  "This connection's gateway is not attached to the hub right now.":
    "이 연결의 게이트웨이가 지금 허브에 붙어 있지 않습니다.",
  "It reconnects on its own; waiting…": "스스로 다시 연결합니다. 기다리는 중…",
  "Connection unreachable": "연결에 닿을 수 없음",
  "The hub could not reach this connection's gateway.":
    "허브가 이 연결의 게이트웨이에 닿지 못했습니다.",
  "not attached": "붙어 있지 않음",
  unreachable: "닿을 수 없음",
  "Could not load sign-in methods.": "로그인 방법을 불러올 수 없습니다.",
  "Sign in with SSO": "SSO로 로그인",
  "Use the administrator token": "관리자 토큰 사용",
  "Administrator token": "관리자 토큰",
  Administrator: "관리자",
  admin: "관리자",
  "Signed in as": "로그인한 사용자",
  "Add a node to get started": "노드를 추가해 시작하세요",
  "A node is a machine of yours that runs cxz. It connects to this hub by itself, and only you can open it.":
    "노드는 cxz를 실행하는 내 컴퓨터입니다. 스스로 이 허브에 연결하며, 나만 열 수 있습니다.",
  "Your nodes": "내 노드",
  "Machines you attached to this hub. Only you can open them.":
    "이 허브에 붙인 내 컴퓨터입니다. 나만 열 수 있습니다.",
  "Everyone's nodes": "모든 사용자의 노드",
  "Administrators can remove a node. Only its owner can open it.":
    "관리자는 노드를 제거할 수 있습니다. 여는 것은 소유자만 할 수 있습니다.",
  "Add node": "노드 추가",
  "No nodes yet.": "아직 노드가 없습니다.",
  "New join token": "새 참여 토큰",
  "Make token": "토큰 만들기",
  "Manage nodes": "노드 관리",
  Rename: "이름 바꾸기",
  "Rename node": "노드 이름 바꾸기",
  "{name} stays attached. Addresses that use its old name stop working.":
    "{name} 노드의 연결은 유지됩니다. 이전 이름을 쓴 주소는 더 이상 열리지 않습니다.",
  "Remove node": "노드 제거",
  "Remove {name}? Its connection ends now, and it has to be added and joined again to come back. Nothing on the machine is deleted.":
    "{name} 노드를 제거할까요? 연결이 바로 끊기며, 다시 쓰려면 노드를 새로 추가하고 참여시켜야 합니다. 컴퓨터에 있는 것은 삭제되지 않습니다.",
  "{name} stays connected until the new token is used on the machine. Then the connection it has now ends, and a new one takes its place.":
    "컴퓨터에서 새 토큰을 사용할 때까지 {name} 노드의 연결은 유지됩니다. 사용하면 지금 연결이 끊기고 새 연결로 바뀝니다.",
  "Use 1–40 lowercase letters, digits or hyphens, starting with a letter or digit.":
    "영문 소문자, 숫자, 하이픈으로 1~40자를 입력하세요. 첫 글자는 하이픈일 수 없습니다.",
  "Lowercase letters, digits and hyphens.":
    "영문 소문자, 숫자, 하이픈을 쓸 수 있습니다.",
  "Join {name}": "{name} 참여시키기",
  "Run these on the machine, one after the other:":
    "컴퓨터에서 다음 명령을 차례로 실행하세요.",
  "The token is shown once, here. It works one time, until:":
    "토큰은 여기서 한 번만 표시됩니다. 한 번만 쓸 수 있으며 만료 시각은 다음과 같습니다:",
  "{name} is attached.": "{name} 노드가 붙었습니다.",
  "Waiting for {name} to attach…": "{name} 노드가 붙기를 기다리는 중…",
  "The token has expired. Close this and make a new join token.":
    "토큰이 만료되었습니다. 창을 닫고 새 참여 토큰을 만드세요.",
  "Last attached": "마지막 연결",
  "not joined yet": "아직 참여하지 않음",
  attached: "붙어 있음",
  suspended: "정지됨",
  "Its owner may no longer sign in to this hub. Nothing is deleted, and it can attach again once they may.":
    "소유자가 더 이상 이 허브에 로그인할 수 없습니다. 삭제된 것은 없으며, 다시 허용되면 노드도 다시 붙을 수 있습니다.",
  "No machine has used its join token yet.":
    "아직 참여 토큰을 사용한 컴퓨터가 없습니다.",
  Open: "열기",
  "Access tokens": "액세스 토큰",
  "Approve a roster app key to let a program use selected methods on your nodes.":
    "프로그램이 내 노드에서 선택한 메서드를 사용하도록 roster 앱 키를 승인하세요.",
  "All my nodes": "내 모든 노드",
  "Allowed methods": "허용한 메서드",
  "Allowed methods, one per line": "허용할 메서드 (한 줄에 하나씩)",
  "Enter at least one allowed method.": "허용할 메서드를 하나 이상 입력하세요.",
  "Enter a positive number of days or leave it blank.":
    "1 이상의 일수를 입력하거나 비워 두세요.",
  "Request approval": "승인 요청",
  "The token request was denied.": "토큰 요청이 거부됐습니다.",
  "The approval code expired. Request a new code.":
    "승인 코드가 만료됐습니다. 새 코드를 요청하세요.",
  "Open your roster account and approve this code. Keep this window open to receive your token.":
    "roster 계정에서 이 코드를 승인하세요. 토큰을 받을 때까지 이 창을 열어 두세요.",
  "Run this command, then paste the token when prompted.":
    "다음 명령을 실행한 뒤 토큰을 요청하면 붙여 넣으세요.",
  "New token": "새 토큰",
  "New access token": "새 액세스 토큰",
  "No access tokens yet.": "아직 액세스 토큰이 없습니다.",
  "Last used": "마지막 사용",
  Expires: "만료",
  expired: "만료됨",
  Revoke: "폐기",
  "Revoke access token": "액세스 토큰 폐기",
  "Revoke {name}? Whatever uses it is cut off now and needs a new token.":
    "{name} 토큰을 폐기할까요? 이 토큰을 쓰는 연결은 바로 끊기며, 다시 쓰려면 새 토큰이 필요합니다.",
  "Give the token a name.": "토큰 이름을 입력하세요.",
  "Where it is used, such as my laptop": "쓰는 곳. 예: 내 노트북",
  "Days until it expires": "만료까지 남은 일수",
  "Copy the token now. It is shown once, here.":
    "지금 토큰을 복사하세요. 여기서 한 번만 표시됩니다.",
  "Your accounts": "내 계정",
  "Kept at this hub and the same on every node of yours. Logins are not: each node is logged in for itself.":
    "이 허브에 보관하며 내 모든 노드에서 같은 계정입니다. 로그인은 보관하지 않으므로 노드마다 따로 로그인합니다.",
  "Add account": "계정 추가",
  "Edit account": "계정 편집",
  "Remove account": "계정 제거",
  "No accounts yet.": "아직 계정이 없습니다.",
  "Unpin provider account": "공급자 계정 고정 해제",
  "Accounts on one node only": "한 노드에만 있는 계정",
  "The hub leaves these alone. Keeping one at the hub changes nothing about it there, and gives your other nodes the same account.":
    "허브는 이 계정을 건드리지 않습니다. 허브에 보관해도 그 노드의 계정은 그대로이며, 다른 노드에도 같은 계정이 생깁니다.",
  "Remove {name}? It is retired on every node of yours: nothing new can use it, while its sessions and logins there stay. You can restore it. A node where it was changed keeps using it.":
    "{name} 계정을 제거할까요? 내 모든 노드에서 사용이 중지되어 새 작업에 쓸 수 없지만, 노드에 있는 세션과 로그인은 남습니다. 나중에 복원할 수 있습니다. 계정을 바꾼 노드에서는 계속 사용됩니다.",
  "Every node of yours that has it follows.":
    "이 계정이 있는 내 모든 노드에 반영됩니다.",
  "Every node of yours gets it. Logging in is done on each node: no login passes through the hub.":
    "내 모든 노드에 전달됩니다. 로그인은 각 노드에서 하며, 로그인 정보는 허브를 거치지 않습니다.",
  "Use 1–63 lowercase letters, digits or hyphens, starting with a letter.":
    "소문자, 숫자, 하이픈 1–63자로 입력하고 문자로 시작하세요.",
  retired: "사용 중지됨",
  "not used there": "이 노드에서 안 씀",
  "its alias is taken there": "노드에서 별칭이 이미 쓰임",
  "another agent's account there": "노드에서는 다른 에이전트의 계정",
  "logged in": "로그인됨",
  "needs a login there": "노드에서 로그인 필요",
  "each session logs in": "세션마다 로그인",
  "login in progress": "로그인 처리 중",
  "On the node: {alias} · {name}": "노드의 계정: {alias} · {name}",
  "bound to a provider account": "공급자 계정에 고정됨",
  "Retire it there": "그 노드에서 사용 중지",
  "Use it on this node": "이 노드에서 사용",
  "Do not use it on this node": "이 노드에서 사용 안 함",
  "{node} goes its own way with the account {name}, and the hub leaves it alone.":
    "{node} 노드는 {name} 계정을 자체적으로 유지하며, 허브는 건드리지 않습니다.",
  "Another account on {node} is called {name}, and the hub does not rename it. Rename either of them, or do not use this one there.":
    "{node} 노드의 다른 계정이 {name} 별칭을 쓰고 있으며, 허브는 그 계정의 이름을 바꾸지 않습니다. 둘 중 하나의 별칭을 바꾸거나, 이 계정을 그 노드에서 사용하지 마세요.",
  "{node} has another agent's account under the same profile key as {name}. The two cannot be one account.":
    "{node} 노드에는 {name} 계정과 프로필 키가 같지만 에이전트가 다른 계정이 있습니다. 두 계정은 하나가 될 수 없습니다.",
  "{name} was removed from the hub, but the account was changed on {node}, so it is still in use there.":
    "{name} 계정은 허브에서 제거되었지만, {node} 노드에서 변경되어 그 노드에서는 계속 사용됩니다.",
  "The account {name} is not as the hub gave it to {node}, so it was not replaced. If it is bound to another provider account there, using the hub's version means logging in again.":
    "{node} 노드의 {name} 계정이 허브가 전달한 것과 달라 덮어쓰지 않았습니다. 그 노드에서 다른 공급자 계정에 고정되어 있다면, 허브의 버전을 사용한 뒤 다시 로그인해야 합니다.",
  "{name} was removed from the hub. On {node} it is retired once the node knows: its sessions stay, and nothing new can use it.":
    "{name} 계정은 허브에서 제거되었습니다. {node} 노드에 전달되면 사용이 중지됩니다. 세션은 남고, 새 작업에는 쓸 수 없습니다.",
  "{name} is not to be used on {node}. If the node has it, it is retired there, with its sessions kept.":
    "{node} 노드에서는 {name} 계정을 쓰지 않습니다. 노드에 있다면 사용이 중지되며, 세션은 남습니다.",
  "Not using {name} on {node} retires it there. Its sessions stay, nothing new can use it, and other nodes are not affected.":
    "{node} 노드에서 {name} 계정을 쓰지 않으면 그 노드에서 사용이 중지됩니다. 세션은 남고 새 작업에는 쓸 수 없으며, 다른 노드에는 영향이 없습니다.",
  Restore: "복원",
  "Your skills": "내 스킬",
  "Kept at this hub and brought to every node of yours. Sessions see a skill from their next start.":
    "이 허브에 보관하고 내 모든 노드에 전달합니다. 세션에는 다음 시작부터 적용됩니다.",
  "Add skill": "스킬 추가",
  "No skills yet.": "아직 스킬이 없습니다.",
  "On by default": "기본으로 켜기",
  "{name} on by default": "{name} 기본으로 켜기",
  Nodes: "노드",
  Node: "노드",
  "removed from the hub": "허브에서 제거됨",
  "Skills on one node only": "한 노드에만 있는 스킬",
  "The hub leaves these alone. Keeping one at the hub brings it to every node of yours, on or off as it is there.":
    "허브는 이 스킬을 건드리지 않습니다. 허브에 보관하면 그 노드의 켜짐 상태 그대로 내 모든 노드에 전달됩니다.",
  "Keep at the hub": "허브에 보관",
  "Remove skill": "스킬 제거",
  "Remove {name}? It is deleted from the hub and from every node of yours, also from one that attaches later. A node where it was changed keeps it.":
    "{name} 스킬을 제거할까요? 허브와 내 모든 노드에서 삭제되며, 나중에 붙는 노드에서도 삭제됩니다. 내용을 바꾼 노드에는 그대로 남습니다.",
  "synced on {count} more": "{count}개 노드 더 동기화됨",
  synced: "동기화됨",
  "on its way": "전달 중",
  "changed there": "노드에서 변경됨",
  "keeps its own": "노드의 버전 유지",
  "did not take it": "받지 않음",
  "once it attaches": "붙으면 전달",
  "{name} on {node}": "{node} 노드의 {name}",
  "{node} keeps its own version of {name}, and the hub leaves it alone.":
    "{node} 노드는 {name} 스킬의 자체 버전을 유지하며, 허브는 건드리지 않습니다.",
  "{name} was removed from the hub, but it was changed on {node}, so it is still there.":
    "{name} 스킬은 허브에서 제거되었지만, {node} 노드에서 내용이 바뀌어 그대로 남아 있습니다.",
  "{node} has a version of {name} that did not come from the hub, so it was not replaced.":
    "{node} 노드의 {name} 스킬은 허브에서 받은 것이 아니어서 덮어쓰지 않았습니다.",
  "Deleting it there cannot be undone.":
    "그 노드에서 삭제하면 되돌릴 수 없습니다.",
  "Using the hub's version replaces the one on the node, which cannot be undone.":
    "허브의 버전을 사용하면 노드에 있는 버전이 바뀌며 되돌릴 수 없습니다.",
  "Keep the node's": "노드의 버전 유지",
  "Delete it there": "그 노드에서 삭제",
  "Use the hub's version": "허브의 버전 사용",
  "Choose the skill's folder, the one with its SKILL.md, or a zip or tar.gz of it. A skill of the same name is replaced whole.":
    "SKILL.md가 있는 스킬 폴더나 그 zip 또는 tar.gz를 선택하세요. 이름이 같은 스킬은 통째로 교체됩니다.",
  "Choose archive": "압축 파일 선택",
  "The archive has {size} MiB. One that is uploaded holds at most 32 MiB. Unpack it and choose the skill's folder.":
    "압축 파일이 {size} MiB입니다. 올리는 압축 파일은 32 MiB까지입니다. 압축을 풀고 스킬 폴더를 선택하세요.",
  "Or the URL of an archive": "또는 압축 파일의 URL",
  "Reading the archive\u2026": "압축 파일을 읽는 중…",
  "The URL still has what is in the library.":
    "URL의 내용이 라이브러리에 있는 것과 같습니다.",
  Archive: "압축 파일",
  "Skill in the archive": "압축 파일 안의 스킬",
  "Choose one": "하나 선택",
  "Its scripts run with the rights of a session. Add only what you trust.":
    "스크립트는 세션의 권한으로 실행됩니다. 신뢰하는 것만 추가하세요.",
  "Look for an update": "업데이트 확인",
  "This reads the URL that {name} came from. Nothing is replaced before you confirm it. If the URL needed something after ?, type that again.":
    "{name}을(를) 가져온 URL을 다시 읽습니다. 확인하기 전에는 아무것도 바꾸지 않습니다. URL에 ? 뒤의 값이 필요했다면 다시 입력하세요.",
  "URL of the archive": "압축 파일 URL",
  "The URL has another archive now.": "이제 URL에 다른 압축 파일이 있습니다.",
  "from {url}": "출처: {url}",
  Read: "읽기",
  Download: "다운로드",
  "Choose folder": "폴더 선택",
  "Choose files": "파일 선택",
  "{name} · files: {count} · {size} KiB":
    "{name} · 파일 {count}개 · {size} KiB",
  "The hub already has {name}. This replaces it, on every node of yours too.":
    "허브에 {name} 스킬이 이미 있습니다. 내 모든 노드에서도 새 내용으로 바뀝니다.",
  "Its name and description then reach every session on every node, unless a project or session decides otherwise.":
    "프로젝트나 세션에서 따로 정하지 않으면, 모든 노드의 모든 세션에 이름과 설명이 전달됩니다.",
  Replace: "바꾸기",
  "There is no SKILL.md in it.": "SKILL.md가 없습니다.",
  "It has {count} files and {size} MiB. A skill holds at most 2,000 files and 16 MiB. Leave out what it does not need, such as installed dependencies.":
    "파일 {count}개, {size} MiB입니다. 스킬은 파일 2,000개, 16 MiB까지입니다. 설치된 의존성처럼 필요 없는 것은 빼세요.",
  "Its SKILL.md does not begin with a name and description.":
    "SKILL.md가 이름과 설명으로 시작하지 않습니다.",
  "This connection is unavailable.": "이 연결을 사용할 수 없습니다.",
  "Page not found": "페이지를 찾을 수 없습니다",
  "{count} more files in Details": "상세 정보에서 파일 {count}개 더 보기",

  Details: "세부 정보",
  Result: "결과",
  Approval: "승인",
  Pending: "대기 중",
  Working: "실행 중",
  Completed: "완료",
  Failed: "실패",
  "Input is not available in the loaded history.":
    "로드된 기록에 입력이 없습니다.",
  "Not recorded: {what}. The history policy has it off.":
    "기록하지 않음: {what}. 기록 정책에서 꺼져 있습니다.",
  "Kept in memory only and lost at a restart: {what}.":
    "메모리에만 보관되어 재시작 때 사라짐: {what}.",
  "Removed by the history storage limit on {when}: {what}.":
    "기록 저장 한도로 {when}에 제거됨: {what}.",
  "Removed by the history storage limit: {what}.":
    "기록 저장 한도로 제거됨: {what}.",
  "No output recorded yet.": "아직 기록된 출력이 없습니다.",
  "No resolution recorded in loaded history.":
    "로드된 기록에 승인 결과가 없습니다.",
  General: "일반",
  "General settings": "일반 설정",
  "Appearance and display language for this browser.":
    "이 브라우저의 외관과 표시 언어 설정입니다.",
  Theme: "테마",
  "Theme settings": "테마 설정",
  Light: "밝게",
  Dark: "어둡게",
  System: "시스템",
  Appearance: "외관",
  "Choose Light, Dark, or follow your system appearance.":
    "밝게, 어둡게 또는 시스템 외관을 선택하세요.",
  "Unsupported theme. Choose light, dark or system.":
    "지원하지 않는 테마입니다. light, dark 또는 system을 선택하세요.",
  "Inherited: {value}": "상속값: {value}",
  "Reset to inherited value": "상속값으로 초기화",
  "{label} custom value": "{label} 직접 입력",
  on: "켜짐",
  off: "꺼짐",
  " (Included in input tokens)": " (입력 토큰에 포함)",
  " (Included in output tokens)": " (출력 토큰에 포함)",
  " · Modified": " · 수정됨",
  " · Simulated": " · 모의 연결",
  API: "API",
  "API time": "API 시간",
  "API time reported by the agent: {duration} ({milliseconds} ms)":
    "에이전트가 보고한 API 시간: {duration} ({milliseconds} ms)",
  "API turns": "API 턴",
  Agent: "에이전트",
  Allow: "허용",
  "Applied setting": "적용된 설정",
  "Apply settings": "설정 적용",
  "Applying…": "적용 중…",
  "Approval question": "승인 질문",
  "Auto · {syntax}": "자동 · {syntax}",
  "Awaiting answer": "응답 대기",
  Canceled: "취소됨",
  "Answer not recorded": "기록된 답변 없음",
  "Hidden answer": "숨겨진 답변",
  Directory: "디렉터리",
  File: "파일",
  "Path suggestions": "경로 힌트",
  "Loading paths…": "경로 불러오는 중…",
  "No matching paths": "일치하는 경로 없음",
  "Directory unavailable": "디렉터리를 읽을 수 없음",
  "Symbolic link": "심볼릭 링크",
  Pipe: "파이프",
  Socket: "소켓",
  "Block device": "블록 장치",
  "Character device": "문자 장치",
  "Unknown file type": "알 수 없는 파일 종류",
  Executable: "실행 가능",
  "Download a container file": "컨테이너 파일 다운로드",
  "Choose a container file: /download <path>":
    "컨테이너 파일을 선택하세요: /download <경로>",
  "Project workspace unavailable": "프로젝트 워크스페이스를 사용할 수 없음",
  "File download was incomplete": "파일 다운로드가 완료되지 않음",
  "Back to sessions": "세션으로 돌아가기",
  "Back to settings": "설정으로 돌아가기",
  "Binary files cannot be previewed.": "바이너리 파일은 미리 볼 수 없습니다.",
  "Cache read": "캐시 읽기",
  "Cache write": "캐시 쓰기",
  "Cannot load history: {error}": "대화 기록을 불러올 수 없습니다: {error}",
  "Cannot load preceding input: {error}":
    "이전 입력을 불러올 수 없습니다: {error}",
  "Cannot open input: {error}": "입력을 열 수 없습니다: {error}",
  "Cannot reach cxz": "cxz에 연결할 수 없습니다",
  "Cannot read model choices: {error}": "모델 목록을 읽을 수 없습니다: {error}",
  "Cannot read settings: {error}": "설정을 읽을 수 없습니다: {error}",
  "Choose a language, then apply it to download its language pack.":
    "언어를 선택하고 설정을 적용하면 언어팩을 다운로드합니다.",
  "Choose spaces or a real tab character":
    "공백을 넣을지 실제 Tab 문자를 넣을지 선택",
  "Close code block {index}": "코드 블록 {index} 닫기",
  "Close details": "세부 정보 닫기",
  "Close file preview": "파일 미리보기 닫기",
  "File actions": "파일 메뉴",
  Auto: "자동 탐지",
  "Plain text": "일반 텍스트",
  "Syntax highlighting": "구문 강조",
  Preview: "미리보기",
  "Preview is available for Markdown files.":
    "Markdown 파일을 미리 볼 수 있습니다.",
  "Markdown preview: {path}": "Markdown 미리보기: {path}",
  "Copy file path": "파일 경로 복사",
  "Close all tabs": "모든 탭 닫기",
  "Close other tabs": "다른 탭 닫기",
  "Close paste preview": "붙여넣기 미리보기 닫기",
  "Close {name}": "{name} 닫기",
  "Code syntax {index}": "코드 문법 {index}",
  "Color palette": "색상 팔레트",
  "Columns used to display a real tab character":
    "실제 Tab 문자가 정렬되는 칸 수",
  Connect: "연결",
  Connected: "연결됨",
  "Connecting…": "연결 중…",
  "Context usage": "컨텍스트 사용량",
  "Usage windows": "사용량 기간별 한도",
  "Continue the conversation…": "대화를 이어가세요…",
  Conversation: "대화",
  "Conversation scroll": "대화 스크롤",
  "Panel scroll": "패널 스크롤",
  Cool: "차가운 색상",
  Copy: "복사",
  Cost: "비용",
  "Ctrl+M: Tab moves focus": "Ctrl+M: Tab 포커스 이동",
  "Current preview": "적용 중인 미리보기",
  Default: "기본값",
  "Default settings shared by browser file views and editors.":
    "브라우저의 파일 뷰와 에디터가 공유하는 기본 설정입니다.",
  Delete: "삭제",
  Submit: "제출",
  Next: "다음",
  Deny: "거절",
  "Design sandbox": "디자인 샌드박스",
  "Directory preview is limited to 2048 entries.":
    "디렉터리 미리보기는 2048개 항목까지 가능합니다.",
  "Directory preview was truncated.":
    "디렉터리 미리보기의 일부가 생략되었습니다.",
  Disconnect: "연결 해제",
  "Disconnected · retrying: {error}": "연결 끊김 · 재시도 중: {error}",
  "Display language": "표시 언어",
  "Duration: {duration}": "소요 시간: {duration}",
  "Earlier history is no longer available.":
    "이전 대화 기록이 더 이상 보관되어 있지 않습니다.",
  "Edit settings.json": "settings.json 편집",
  Editor: "에디터",
  "Editor changes are saved immediately in this browser.":
    "이 브라우저의 에디터 설정은 즉시 저장됩니다.",
  "Editor settings": "에디터 설정",
  Effort: "추론 강도",
  "Effort: {value} ({source})": "추론 강도: {value} ({source})",
  "Entire turn": "턴 전체",
  "Expand source": "원문 펼치기",
  Expand: "펼치기",
  Export: "내보내기",
  "Fake agent · no accounts or real tasks":
    "모의 에이전트 · 실제 계정이나 작업 없음",
  Fast: "빠르게",
  "File preview": "파일 미리보기",
  "File preview is limited to 1 MiB.": "파일 미리보기는 1 MiB까지 가능합니다.",
  "File preview: {path}": "파일 미리보기: {path}",
  Files: "파일",
  "Finish code block": "코드 블록 끝내기",
  "First projects": "첫 프로젝트 목록",
  "Global editor": "전역 에디터",
  "Hide terminal": "터미널 숨기기",
  Import: "가져오기",
  "Imported settings saved.": "가져온 설정을 저장했습니다.",
  "Indent {count} spaces": "{count}칸 들여쓰기",
  "Indentation size": "들여쓰기 칸 수",
  "Inherit global": "전역 설정 상속",
  Input: "입력",
  "Insert a tab character": "Tab 문자 입력",
  "Invalid settings file: {error}": "설정 파일 오류: {error}",
  "JSON · Ctrl+Enter: Save": "JSON · Ctrl+Enter: 저장",
  "Jump to user message": "사용자 입력으로 이동",
  "Choose the interface language.": "인터페이스 언어를 선택합니다.",
  Language: "언어",
  "Language applied.": "언어를 적용했습니다.",
  "Language changes apply to this browser. Conversation content and code are preserved.":
    "언어 설정은 이 브라우저에 적용됩니다. 대화 내용과 코드는 그대로 유지됩니다.",
  "Language settings": "언어 설정",
  "Last model call": "마지막 모델 호출",
  "Last week": "지난주",
  Latest: "최신 대화",
  "Just now": "방금",
  Fork: "분기",
  "Fork session": "세션 분기",
  "Where it goes": "분기한 세션이 놓일 곳",
  "Inherited from this conversation when empty":
    "비워두면 이 대화의 제목을 물려받습니다",
  "Assigned automatically when empty": "비워두면 자동으로 지정됩니다",
  "Forking into another connection is not available from the browser yet.":
    "다른 connection으로 분기하는 기능은 아직 브라우저에서 쓸 수 없습니다.",
  Live: "실시간",
  "Loading files…": "파일 로딩 중…",
  "Loading projects…": "프로젝트 로딩 중…",
  "Loading sandbox · {loaded} MB{total}": "샌드박스 로딩 · {loaded} MB{total}",
  "Loading workspace…": "워크스페이스 로딩 중…",
  "Loading…": "로딩 중…",
  "Loading session…": "세션을 불러오는 중…",
  "This session's project is asleep.": "이 세션의 프로젝트가 잠들어 있습니다.",
  "It was idle, so it was put to sleep. The conversation is kept and is shown once the project runs again.":
    "유휴 상태여서 잠들었습니다. 대화는 보존되어 있으며 프로젝트가 다시 실행되면 표시됩니다.",
  "Waking…": "깨우는 중…",
  "Wake project": "프로젝트 깨우기",
  "Loading conversation…": "대화를 불러오는 중…",
  "Retrying conversation…": "대화 로딩을 다시 시도하는 중…",
  "Long history": "긴 대화 기록",
  Message: "메시지",
  Model: "모델",
  "Model: {value} ({source})": "모델: {value} ({source})",
  Monochrome: "흑백",
  "More projects →": "프로젝트 더 보기 →",
  "More sessions": "세션 더 보기",
  Muted: "차분한 색상",
  "No projects yet.": "아직 프로젝트가 없습니다.",
  "No sessions": "세션 없음",
  Normal: "보통",
  "Open files": "열린 파일",
  Other: "직접 입력",
  "Other answer: {question}": "직접 입력: {question}",
  "Other project": "다른 프로젝트",
  Output: "출력",
  Pace: "속도",
  "Paste source": "붙여넣기 원문",
  "View pasted text": "붙여넣은 텍스트 보기",
  "Paste storage has reached 32 MiB.":
    "붙여넣기 보관 공간이 32 MiB에 도달했습니다.",
  "Paste · {lines} lines · {bytes}B": "붙여넣기 · {lines}줄 · {bytes}B",
  "Pastes are limited to 1 MiB.": "붙여넣기는 1 MiB까지 가능합니다.",
  "Project checklist": "프로젝트 체크리스트",
  "Project list": "프로젝트 목록",
  Projects: "프로젝트",
  "Projects and sessions": "프로젝트와 세션",
  "Projects view": "프로젝트 보기",
  "Provider choices not reported": "에이전트가 선택지를 보고하지 않았습니다",
  "Provider default": "공급자 기본값",
  "What the agent offers. Log in under Settings › Auxiliary AI to see what this account may use.":
    "에이전트가 제공하는 목록입니다. 이 계정이 쓸 수 있는 모델을 보려면 설정 › 보조 AI에서 로그인하세요.",
  "Another model…": "다른 모델…",
  "Model ID": "모델 ID",
  "An ID or alias as the agent takes it, without spaces. It is not checked against the list.":
    "에이전트가 받는 ID나 별칭을 공백 없이 입력하세요. 목록에 있는지는 확인하지 않습니다.",
  Permissions: "권한",
  "Waiting for approval": "승인 대기 중",
  "{count} more": "외 {count}건",
  "Choose an account to see its models.": "계정을 고르면 모델 목록이 나옵니다.",
  "Loading model choices…": "모델 목록을 불러오는 중…",
  "Reading this account's models needs a login under Settings › Auxiliary AI.":
    "이 계정의 모델을 읽으려면 설정 › 보조 AI에서 로그인해야 합니다.",
  "Model choices are unavailable for this account.":
    "이 계정의 모델 목록을 읽을 수 없습니다.",
  "This account does not report {model}.":
    "이 계정은 {model} 모델을 보고하지 않습니다.",
  "For this session. The composer can change it later.":
    "이 세션에 적용됩니다. 나중에 입력창에서 바꿀 수 있습니다.",
  "Default for this agent in this browser":
    "이 브라우저에서 이 에이전트의 기본 모델로",
  "{name}: Enter a model ID without spaces, at most 200 bytes.":
    "{name}: 공백 없이 200바이트 이하의 모델 ID를 입력하세요.",
  "This installation's default model could not be read.":
    "이 설치본의 기본 모델을 읽지 못했습니다.",
  "The default of this installation for new sessions.":
    "이 설치본이 새 세션에 쓰는 기본 모델입니다.",
  "New sessions": "새 세션",
  "This installation does not keep default models. Update its cxz.":
    "이 설치본은 기본 모델을 저장하지 못합니다. cxz를 업데이트하세요.",
  "The model a new session starts with, for everyone who uses this installation. Existing sessions keep theirs; change those in their own composer.":
    "새 세션이 시작할 때 쓰는 모델이며, 이 설치본을 쓰는 모두에게 적용됩니다. 기존 세션의 모델은 그대로이고 각 세션의 입력창에서 바꿉니다.",
  "Default model for {agent}": "{agent} 기본 모델",
  "Model list from": "모델 목록을 읽을 계정",
  "No {agent} account to read a model list from.":
    "모델 목록을 읽을 {agent} 계정이 없습니다.",
  "Reported for {account} at {time}.":
    "{account} 계정에서 {time}에 읽었습니다.",
  "Refresh the {agent} model list": "{agent} 모델 목록 새로 고침",
  "This browser starts with {model} instead.":
    "이 브라우저는 대신 {model}(으)로 시작합니다.",
  "Use the installation's": "설치본의 기본값 사용",
  "Catalog as of {time}": "{time} 기준 목록",
  "Applied value unconfirmed": "적용 값 미확인",
  "Refresh choices": "목록 새로 고침",
  "The agent could not report its model choices.":
    "에이전트가 모델 목록을 보고하지 못했습니다.",
  "The agent has not answered yet. These are the earlier choices.":
    "에이전트가 아직 답하지 않았습니다. 이전 목록을 그대로 보여줍니다.",
  "Provider has not confirmed the setting":
    "에이전트가 설정 적용을 확인하지 않았습니다",
  "Provider rejected the input": "에이전트가 입력을 거절했습니다",
  "Provider rejected the setting": "에이전트가 설정을 거절했습니다",
  "Read only": "읽기 전용",
  Reasoning: "추론",
  Reconnect: "다시 연결",
  "Refresh files": "파일 새로고침",
  "Reload saved file": "저장된 파일 다시 읽기",
  "Remaining quota not reported": "잔량을 보고하지 않았습니다",
  "Remaining quota {percent}%": "잔량 {percent}%",
  "Reported by response": "응답 보고값",
  "Request details": "요청 세부 정보",
  "Requested setting": "요청한 설정",
  Reset: "초기화",
  "Reset sandbox": "샌드박스 초기화",
  Resources: "리소스",
  "Response metrics": "응답 메트릭",
  Retry: "재시도",
  Save: "저장",
  "Saved.": "저장되었습니다.",
  Scenario: "시나리오",
  Seed: "시드",
  "Seed must be an integer from 0 to 4294967295.":
    "시드는 0에서 4294967295 사이의 정수여야 합니다.",
  "Seeded random work": "시드 기반 임의 작업",
  "Select a file to preview.": "미리 볼 파일을 선택하세요.",
  "Select a project to browse its sessions.":
    "세션을 탐색할 프로젝트를 선택하세요.",
  "Select a session to continue.": "계속할 세션을 선택하세요.",
  Send: "전송",
  Session: "세션",
  "Session menu": "세션 메뉴",
  "Session editor": "세션 대화 에디터",
  "Session information": "세션 정보",
  "Session list": "세션 목록",
  Sessions: "세션",
  Search: "검색",
  "Recent searches": "최근 검색",
  "Repeat this search": "다시 검색",
  Filters: "필터",
  Results: "결과",
  Substring: "부분 일치",
  "Regular expression": "정규식",
  "Fuzzy search": "유사 검색",
  "Case insensitive": "대소문자 무시",
  "No date filters": "기간 필터 없음",
  "From {date} (UTC)": "{date}부터 (UTC)",
  "Before {date} (UTC)": "{date} 이전 (UTC)",
  "Partial results": "일부 결과",
  "Sessions view": "세션 보기",
  Settings: "설정",
  "Settings file editor": "설정 파일 에디터",
  "Settings file for this browser": "이 브라우저의 설정 파일",
  "Settings files are limited to 1 MiB.":
    "설정 파일은 1 MiB까지 저장할 수 있습니다.",
  "Settings have changed. Reload the saved file before editing.":
    "설정 파일이 변경되었습니다. 저장된 파일을 다시 읽은 뒤 수정하세요.",
  "Settings must be a JSON object.": "settings는 JSON 객체여야 합니다.",
  "Settings navigation": "설정 탐색",
  "Settings require an idle session": "설정 변경은 유휴 세션에서 가능합니다",
  "Settings topics": "설정 주제",
  "Settings view": "설정 보기",
  "Shell exited": "셸 종료",
  "Sign out": "로그아웃",
  "Sign out failed": "로그아웃 실패",
  "Simulated connection": "모의 연결",
  "Simulated error": "모의 오류",
  "Simulated · /workspace": "모의 연결 · /workspace",
  Slow: "느리게",
  Spaces: "공백",
  "Spaces inserted with Tab or removed with Shift+Tab":
    "Tab으로 넣거나 Shift+Tab으로 지울 공백 수",
  "Starting sandbox again, without its cache…":
    "캐시 없이 샌드박스를 다시 시작합니다…",
  "The first attempt stalled; this sandbox started on a retry.":
    "첫 시작이 지연되어 샌드박스를 다시 시작했습니다.",
  "Starting sandbox…": "샌드박스 시작 중…",
  "Stopped session": "중지된 세션",
  "Stored value": "저장된 값",
  "Summarizing…": "요약 중…",
  Summary: "요약",
  "Submit answers": "답변 제출",
  "Syntax highlighting colors": "코드의 syntax highlight 색상",
  "Tab character": "Tab 문자",
  "Tab display width": "Tab 문자 표시 폭",
  "Tab input": "Tab 입력 방식",
  "Tab: Move focus · Ctrl+M: Indentation mode":
    "Tab: 포커스 이동 · Ctrl+M: 들여쓰기 모드",
  "Tab: Move focus. Ctrl+M: Switch to indentation mode.":
    "Tab: 포커스 이동. Ctrl+M: 들여쓰기 모드로 전환.",
  "Tab: {action} · Shift+Tab: Outdent · Ctrl+M: Focus traversal mode":
    "Tab: {action} · Shift+Tab: 내어쓰기 · Ctrl+M: 포커스 이동 모드",
  "Tab: {action}. Shift+Tab: Outdent. Ctrl+M: Toggle Tab focus traversal.":
    "Tab: {action}. Shift+Tab: 내어쓰기. Ctrl+M: Tab 포커스 이동 전환.",
  Terminal: "터미널",
  "Terminal disconnected; reconnect to try again":
    "터미널 연결이 끊겼습니다. 다시 연결하세요",
  "Terminal input is congested; reconnect to try again":
    "터미널 입력이 지연되고 있습니다. 다시 연결하세요",
  "Terminal input queue is full": "터미널 입력 대기열이 가득 찼습니다",
  "The input has changed. Reopen the chip.":
    "입력 내용이 변경되었습니다. chip을 다시 열어주세요.",
  "The saved settings file has changed. Your draft was preserved. Reload before saving.":
    "저장된 설정 파일이 변경되었습니다. 수정 중인 내용은 유지했습니다. 다시 읽은 뒤 저장하세요.",
  "There are no paste chips in this input.":
    "현재 입력에 붙여넣기 chip이 없습니다.",
  "This input is no longer available in retained history.":
    "이 입력은 더 이상 보관된 대화 기록에 없습니다.",
  "This request form is not supported in the web client yet. Complete it in the TUI.":
    "이 요청 양식은 아직 웹에서 지원하지 않습니다. TUI에서 완료하세요.",
  "Time cxz received and recorded the response":
    "cxz가 응답을 수신해 기록한 시각",
  "Time measured by cxz from input to turn completion, including tool and approval waits":
    "cxz가 입력 전송부터 턴 종료까지 측정한 시간 (도구·승인 대기 포함)",
  "Toggle workspace terminal": "워크스페이스 터미널 열기/닫기",
  Tools: "도구",
  Total: "전체",
  "Turn duration reported by the agent": "에이전트가 보고한 턴 소요 시간",
  "Type your answer…": "직접 답변을 입력하세요…",
  "Unable to apply the language. Your previous language and saved settings are unchanged.":
    "언어를 적용하지 못했습니다. 이전 언어와 저장된 설정은 그대로 유지됩니다.",
  "Unable to load the language pack. Your previous language is still active.":
    "언어팩을 불러오지 못했습니다. 이전 언어를 유지합니다.",
  "Unknown server": "알 수 없는 서버",
  "Unset values inherit global editor settings. These settings also apply to question answers.":
    "값을 지정하지 않은 항목은 전역 에디터 설정을 상속합니다. Question 답변에도 적용됩니다.",
  "Unsupported display language. Choose en or ko.":
    "지원하지 않는 표시 언어입니다. en 또는 ko를 선택하세요.",
  Usage: "사용량",
  "VS Code workspace": "VS Code 워크스페이스",
  "View paste source: {lines} lines, {bytes} bytes":
    "붙여넣기 원문 보기: {lines}줄, {bytes} bytes",
  "View source · Ctrl+P": "원문 보기 · Ctrl+P",
  Warm: "따뜻한 색상",
  "Web access token": "웹 액세스 토큰",
  "Workspace editor": "워크스페이스 에디터",
  "Workspace files": "워크스페이스 파일",
  "Workspace terminal": "워크스페이스 터미널",
  "Workspace unavailable": "워크스페이스를 사용할 수 없음",
  "Workspace unavailable.": "워크스페이스를 사용할 수 없습니다.",
  Yesterday: "어제",
  "Your projects, wherever you are.": "어디서든 내 프로젝트와 함께.",
  "Your workspace": "내 워크스페이스",
  "settings.json Import": "settings.json 가져오기",
  "{count} columns": "{count}칸",
  "{count} days ago": "{count}일 전",
  "{count} hour ago": "{count}시간 전",
  "{count} hours ago": "{count}시간 전",
  "{count} minute ago": "{count}분 전",
  "{count} minutes ago": "{count}분 전",
  "{error}. The result may be unknown after a disconnect; inspect the conversation before retrying.":
    "{error}. 연결이 끊긴 경우 결과가 불확실할 수 있습니다. 재시도하기 전에 대화를 확인하세요.",
  "{label} choices": "{label} 선택지",
  "Scroll {label} choices": "{label} 선택지 스크롤",
  "Scroll {label}": "{label} 스크롤",
  "{minutes}m {seconds}s": "{minutes}분 {seconds}초",
  "{name} — {scope}: {count} tokens{included}":
    "{name} — {scope}: {count} tokens{included}",
  "{name}: Choose a supported color palette.":
    "{name}: 지원하는 색상 팔레트를 선택하세요.",
  "{name}: Enter an integer between 1 and 16.":
    "{name}: 1–16 사이의 정수를 입력하세요.",
  "{name}: Enter true or false.": "{name}: true 또는 false를 입력하세요.",
  "{name}: {value}": "{name}: {value}",
  "{percent}% remaining": "{percent}% 남음",
  "{seconds}s": "{seconds}초",
  "Font family": "글꼴",
  "Font used for editor text and line numbers":
    "에디터 본문과 줄번호에 사용할 글꼴",
  "System monospace": "시스템 고정폭 글꼴",
  "Browser monospace": "브라우저 고정폭 글꼴",
  "Custom font": "직접 지정",
  "Enter font families available on your device, separated by commas.":
    "기기에 설치된 글꼴 이름을 쉼표로 구분해 입력하세요.",
  "Apply font": "글꼴 적용",
  "Enter a valid CSS font family list.": "올바른 CSS 글꼴 목록을 입력하세요.",
  "{label} custom font family": "{label} 직접 지정 글꼴",
  "{name}: Enter a non-empty font family list.":
    "{name}: 비어 있지 않은 글꼴 목록을 입력하세요.",
  "Browser monospace follows your browser's fixed-width font preference. Custom fonts must be available on your device; list fallback fonts separated by commas.":
    "브라우저 고정폭 글꼴은 브라우저의 고정폭 글꼴 설정을 따릅니다. 직접 지정한 글꼴은 기기에 있어야 하며, 대체 글꼴을 쉼표로 구분해 함께 적을 수 있습니다.",
  "Google Fonts": "Google Fonts",
  "Loading font…": "글꼴 불러오는 중…",
  "{label} Google Fonts family": "{label} Google Fonts 글꼴 이름",
  "Enter a Google Fonts family name.": "Google Fonts 글꼴 이름을 입력하세요.",
  "Could not load the font. Check the name or connection and try again.":
    "글꼴을 불러오지 못했습니다. 이름이나 연결 상태를 확인하고 다시 시도하세요.",
  "Enter a family from Google Fonts, such as Roboto Mono, JetBrains Mono or Noto Sans KR. Only the selected font is downloaded.":
    "Roboto Mono, JetBrains Mono, Noto Sans KR 등 Google Fonts의 글꼴 이름을 입력하세요. 선택한 글꼴만 내려받습니다.",
  "{name}: Enter a font family list or a Google Fonts selection.":
    "{name}: 글꼴 목록 또는 Google Fonts 선택 정보를 입력하세요.",
  "Browser monospace follows your browser's fixed-width font preference. Custom fonts use local font families. Google Fonts are downloaded on demand and cached by your browser.":
    "브라우저 고정폭 글꼴은 브라우저 설정을 따릅니다. 직접 지정한 글꼴은 기기의 글꼴을 사용합니다. Google Fonts는 필요할 때 내려받아 브라우저에서 캐시합니다.",
  "Stop session": "세션 정지",
  "Action failed. Please try again.": "작업에 실패했습니다. 다시 시도하세요.",
  "Question steps": "질문 단계",
  Question: "질문",
  "Question {number}": "질문 {number}",
  Answer: "답변",
  "Answer: {question}": "답변: {question}",
  "Edit {label}": "{label} 편집",
  "Enter a session title.": "세션 제목을 입력하세요.",
  "Alias must be 3–20 characters: lowercase letters, digits and single hyphens, beginning with a letter.":
    "별칭은 소문자로 시작하는 3–20자의 소문자, 숫자, 단일 하이픈이어야 합니다.",
  Confirm: "확인",
  Title: "제목",
  "Unread error": "확인하지 않은 오류",
  "Unread response": "읽지 않은 응답",
  "{count} unread sessions": "읽지 않은 세션 {count}개",
  "Included in alerts": "알림 집계에 포함됨",
  "Excluded from alerts": "알림 집계에서 제외됨",
  "{count} error alerts": "오류 알림 {count}개",
  Notifications: "알림",
  "Notification sounds": "알림 소리",
  "Play a sound when a response finishes or a new question arrives.":
    "응답이 완료되거나 새 질문이 도착하면 소리를 재생합니다.",
  "Sounds become available after interacting with the page. Tab indicators do not request notification permission.":
    "페이지를 클릭하거나 키를 누른 뒤 소리가 재생됩니다. 탭 표시는 알림 권한을 요청하지 않습니다.",
  "Upload interrupted. Remove this chip and select the file again.":
    "업로드가 중단됐습니다. 이 칩을 제거하고 파일을 다시 선택하세요.",
  Name: "이름",
  Connections: "연결",
  Installation: "설치",
  "The server behind the selected connection, shared by everyone who uses it.":
    "선택한 연결이 가리키는 서버입니다. 이 서버를 쓰는 모든 사람이 공유합니다.",
  "Only an administrator of this hub can see and control its installation.":
    "이 허브의 설치는 허브 관리자만 보고 제어할 수 있습니다.",
  Version: "버전",
  Revision: "리비전",
  Channel: "채널",
  "Pinned version": "고정된 버전",
  "Not pinned": "고정 안 함",
  "This installation does not report its version.":
    "이 설치는 버전을 알려주지 않습니다.",
  "On Kubernetes the version is the image tag of the manager's Deployment. Change it where the installation is declared.":
    "Kubernetes에서는 매니저 Deployment의 이미지 태그가 버전입니다. 설치를 선언한 곳에서 바꾸세요.",
  "Shows what is installed and its channel or pin.":
    "설치된 버전과 채널 또는 고정 상태를 보여줍니다.",
  "Switches now to a channel (@edge, @stable) or a version. It restarts the manager, this web page's server, projects and sessions, and interrupts running work.":
    "채널(@edge, @stable)이나 특정 버전으로 바로 바꿉니다. 매니저, 이 웹 페이지의 서버, 프로젝트와 세션을 다시 시작하므로 진행 중인 작업이 중단됩니다.",
  "Looks for a newer build on the channel without restarting anything.":
    "다시 시작하지 않고 채널에 새 빌드가 있는지 확인합니다.",
  "Updates the manager to that build once sessions are idle, instead of at the next daily check.":
    "다음 일일 확인을 기다리지 않고, 세션이 유휴 상태가 되면 매니저를 그 빌드로 업데이트합니다.",
  "The version is changed on the installation's own host, not from the web: a switch interrupts running work and replaces the server of this page.":
    "버전은 웹이 아니라 설치된 호스트에서 바꿉니다. 전환하면 진행 중인 작업이 중단되고 이 페이지의 서버도 교체되기 때문입니다.",
  "Host commands": "호스트 명령",
  "Docker engine": "Docker 엔진",
  "Docker engine started.": "Docker 엔진을 시작했습니다.",
  "Docker engine stopped.": "Docker 엔진을 중지했습니다.",
  "Build cache cleaned.": "빌드 캐시를 정리했습니다.",
  "Not available here: projects on Kubernetes run as pods, without a shared Docker engine.":
    "여기서는 사용할 수 없습니다. Kubernetes의 프로젝트는 공유 Docker 엔진 없이 파드로 실행됩니다.",
  "Not available here: this installation has no shared Docker engine.":
    "여기서는 사용할 수 없습니다. 이 설치에는 공유 Docker 엔진이 없습니다.",
  "This installation does not report its Docker engine.":
    "이 설치는 Docker 엔진 상태를 알려주지 않습니다.",
  "Stop Docker engine": "Docker 엔진 중지",
  "Every project of this installation shares this engine. Docker builds and containers running in it are interrupted.":
    "이 설치의 모든 프로젝트가 이 엔진을 함께 씁니다. 엔진에서 실행 중인 Docker 빌드와 컨테이너가 중단됩니다.",
  "Images, volumes and build cache are kept. Starting a project starts the engine again while its mode is on.":
    "이미지, 볼륨, 빌드 캐시는 유지됩니다. 모드가 켜져 있으면 프로젝트를 시작할 때 엔진도 다시 시작됩니다.",
  "Clean build cache": "빌드 캐시 정리",
  Clean: "정리",
  "All unused build cache of the shared Docker engine is deleted, so the next builds in every project take longer. Images, containers and volumes are kept.":
    "공유 Docker 엔진에서 사용하지 않는 빌드 캐시를 모두 삭제하므로, 모든 프로젝트의 다음 빌드가 오래 걸립니다. 이미지, 컨테이너, 볼륨은 유지됩니다.",
  "Not running": "실행 중 아님",
  Mode: "모드",
  Image: "이미지",
  "Image after a restart": "다시 시작한 뒤의 이미지",
  "Build cache": "빌드 캐시",
  Reclaimable: "회수 가능",
  "The engine is turned off in the settings of its host.":
    "호스트 설정에서 엔진이 꺼져 있습니다.",
  "Changes from the web": "웹에서 변경",
  "Web gateway": "웹 게이트웨이",
  "Browser address": "브라우저 주소",
  "Listens on": "수신 주소",
  Encryption: "암호화",
  "By the gateway's certificate": "게이트웨이 인증서 사용",
  "By a proxy in front": "앞단 프록시가 처리",
  "None: this machine only": "없음(이 컴퓨터 전용)",
  "Certificate for": "인증서 대상",
  "Cannot be read": "읽을 수 없음",
  "Certificate expires": "인증서 만료",
  "Sign-in token": "로그인 토큰",
  Present: "있음",
  Missing: "없음",
  Container: "컨테이너",
  "The certificate has expired.": "인증서가 만료됐습니다.",
  "The gateway is older than the Manager. Run `cxz web up` on the host.":
    "게이트웨이가 Manager보다 이전 버전입니다. 호스트에서 `cxz web up`을 실행하세요.",
  "Not applied yet: it still serves {origin} on {listen}. Run `cxz web up` on the host, then open the new address and sign in again.":
    "아직 적용되지 않아 {listen}에서 {origin}을 계속 제공합니다. 호스트에서 `cxz web up`을 실행한 뒤 새 주소를 열어 다시 로그인하세요.",
  "Change addresses": "주소 변경",
  "There is no web.json in this installation's state directory, so its addresses are changed on the host.":
    "이 설치의 상태 디렉터리에 web.json이 없으므로 주소는 호스트에서 바꿔야 합니다.",
  "Applying addresses, and replacing the token or the certificate, is done on the host: it replaces this page's server, and a mistake would lock every browser out.":
    "주소 적용, 토큰 교체, 인증서 교체는 호스트에서 합니다. 이 페이지의 서버가 교체되며, 잘못되면 모든 브라우저가 접속할 수 없게 되기 때문입니다.",
  "Makes a new sign-in token. It signs everyone out once `cxz web up` applies it; sign in with the token in that file.":
    "새 로그인 토큰을 만듭니다. `cxz web up`으로 적용하면 모두 로그아웃되며, 그 파일의 토큰으로 다시 로그인합니다.",
  "Applies web.json, a renewed certificate and a new token. Everyone signs in again; agents keep running.":
    "web.json, 갱신한 인증서, 새 토큰을 적용합니다. 모두 다시 로그인해야 하며, 에이전트는 계속 실행됩니다.",
  "Saved in web.json. Run `cxz web up` on the host to apply it.":
    "web.json에 저장했습니다. 적용하려면 호스트에서 `cxz web up`을 실행하세요.",
  "Nothing changes until `cxz web up` runs on the host. After that, this page's address stops working: open the new one and sign in again. Agents keep running.":
    "호스트에서 `cxz web up`을 실행하기 전에는 아무것도 바뀌지 않습니다. 실행한 뒤에는 이 페이지의 주소가 동작하지 않으니 새 주소를 열어 다시 로그인하세요. 에이전트는 계속 실행됩니다.",
  "Listening on 0.0.0.0 or a network address lets other machines reach this gateway, and needs an https address with a certificate.":
    "0.0.0.0이나 네트워크 주소에서 수신하면 다른 컴퓨터도 이 게이트웨이에 접속할 수 있으며, 인증서가 있는 https 주소가 필요합니다.",
  "Changing host settings": "호스트 설정 변경",
  "Engine settings": "엔진 설정",
  "Edits docker.mode, docker.image and docker.compose.":
    "docker.mode, docker.image, docker.compose를 편집합니다.",
  "Applies them. Other settings than before restart the engine and end what runs in it.":
    "설정을 적용합니다. 이전과 다르면 엔진이 다시 시작되고 그 안에서 실행 중인 작업이 종료됩니다.",
  "What this installation's host has saved for the Docker engine above. The engine itself keeps what was applied last.":
    "위 Docker 엔진에 대해 이 설치의 호스트에 저장된 설정입니다. 엔진은 마지막으로 적용한 설정을 유지합니다.",
  "{image} (default)": "{image} (기본값)",
  Override: "오버라이드",
  "Edited on the host": "호스트에서 편집",
  Set: "설정됨",
  "Allow and save": "허용하고 저장",
  "Between 1 and 3660 days, and between 1 and 1024 MiB.":
    "1~3660일, 1~1024 MiB 사이여야 합니다.",
  "Built-in": "내장",
  "Check projects": "프로젝트 확인",
  "Days to keep": "보존 일수",
  "Delete and use the built-in": "삭제하고 내장 템플릿 사용",
  "Devcontainer defaults": "Devcontainer 기본값",
  "Edit Compose override": "Compose override 편집",
  "Edit template": "템플릿 편집",
  "Edit usage collection": "사용량 수집 편집",
  "Edits telemetry.retention_days and telemetry.queue_mib.":
    "telemetry.retention_days와 telemetry.queue_mib를 편집합니다.",
  "Edits the shared Compose override. The template is the devcontainer directory beside settings.jsonc.":
    "공유 Compose override를 편집합니다. 템플릿은 settings.jsonc 옆의 devcontainer 디렉터리입니다.",
  "Has a devcontainer of its own": "자체 devcontainer 있음",
  "In the Manager": "Manager에 적용됨",
  "Kept for": "보존 기간",
  "Needs to be recreated": "재생성 필요",
  "No container, or none to compare": "컨테이너가 없거나 비교할 수 없음",
  "Not applied yet. These settings take effect when the Manager is installed again, on the host:":
    "아직 적용되지 않았습니다. 이 설정은 호스트에서 Manager를 다시 설치해야 적용됩니다:",
  "Could not determine which files this project uses.":
    "이 프로젝트가 사용하는 파일을 확인할 수 없습니다.",
  "Once applied, usage older than this is permanently removed.":
    "적용되면 이보다 오래된 사용량 기록이 영구히 삭제됩니다.",
  "Project containers": "프로젝트 컨테이너",
  "Queue on disk": "디스크 큐",
  "Queue on disk (MiB)": "디스크 큐(MiB)",
  "Replaces the Manager with the same image. Run it when no work is in progress.":
    "같은 이미지로 Manager를 교체합니다. 진행 중인 작업이 없을 때 실행하세요.",
  "Running containers stay as they are. A container takes this when it is created or recreated.":
    "실행 중인 컨테이너는 그대로입니다. 컨테이너를 만들거나 재생성할 때 적용됩니다.",
  "Saved on the host, and not applied yet.":
    "호스트에 저장했으며, 아직 적용되지 않았습니다.",
  "Saved on the host, but not given to the Manager. {error}":
    "호스트에 저장했지만 Manager에 전달하지 못했습니다. {error}",
  "Saved on the host.": "호스트에 저장했습니다.",
  "Saved. Containers take it when they are created or recreated.":
    "저장했습니다. 컨테이너를 만들거나 재생성할 때 적용됩니다.",
  "The Manager has these settings, and ClickHouse or the Collector does not follow them yet. The Manager keeps trying.":
    "Manager에는 이 설정이 있지만 ClickHouse나 Collector에는 아직 반영되지 않았습니다. Manager가 계속 시도합니다.",
  "The files of this installation's own template are deleted from the host. Running containers stay as they are.":
    "이 설치의 자체 템플릿 파일이 호스트에서 삭제됩니다. 실행 중인 컨테이너는 그대로입니다.",
  "The token counts and costs behind the usage pages, kept in this installation. Collection is always on.":
    "사용량 화면에 쓰이는 토큰 수와 비용으로, 이 설치 안에 보관됩니다. 수집은 항상 켜져 있습니다.",
  "This gives the container of every project that uses it access to the host. Each project is still asked before its container starts with it:":
    "이 변경은 이를 사용하는 모든 프로젝트의 컨테이너에 호스트 접근 권한을 줍니다. 컨테이너를 시작하기 전에 프로젝트마다 다시 확인합니다:",
  "This installation's own": "이 설치의 자체 템플릿",
  "This is a copy of the built-in template. Saving it makes it this installation's own.":
    "내장 템플릿의 사본입니다. 저장하면 이 설치의 자체 템플릿이 됩니다.",
  "Up to date": "최신",
  "Usage collection": "사용량 수집",
  "Use the built-in template": "내장 템플릿 사용",
  "Uses the default template": "기본 템플릿 사용",
  "What every project's container gets: the Compose override is merged into each, and the template makes those of projects without a devcontainer of their own.":
    "모든 프로젝트의 컨테이너에 적용되는 것입니다. Compose override는 각 컨테이너에 병합되고, 자체 devcontainer가 없는 프로젝트의 컨테이너는 템플릿으로 만듭니다.",
  "Which projects use the default template, and whose container was made with files that have changed since. Recreate those from the project's page: it ends what runs in them.":
    "기본 템플릿을 사용하는 프로젝트와, 컨테이너를 만든 뒤 파일이 바뀐 프로젝트를 보여 줍니다. 프로젝트 페이지에서 재생성하세요. 재생성하면 컨테이너 안에서 실행 중인 작업이 끝납니다.",
  "settings.jsonc has telemetry.enabled off. It no longer has an effect.":
    "settings.jsonc에서 telemetry.enabled가 꺼져 있지만 더 이상 효과가 없습니다.",
  "1 day": "1일",
  "{count} days": "{count}일",
  "{name} is edited on the host: {reason}":
    "{name}은(는) 호스트에서 편집합니다: {reason}",
  "Edit engine settings": "엔진 설정 편집",
  "Apply to the engine": "엔진에 적용",
  "Saved on the host. The engine is unchanged yet.":
    "호스트에 저장했습니다. 엔진에는 아직 적용되지 않았습니다.",
  "Turn off": "끄기",
  "Restart and apply": "다시 시작하고 적용",
  "Engine settings applied.": "엔진 설정을 적용했습니다.",
  "The shared engine is removed. Docker builds and containers of every project running in it end now, and projects have no Docker until it is turned on again.":
    "공유 엔진을 제거합니다. 엔진에서 실행 중인 모든 프로젝트의 Docker 빌드와 컨테이너가 바로 종료되고, 다시 켤 때까지 프로젝트에서 Docker를 쓸 수 없습니다.",
  "If the settings differ from the running engine's, it is restarted: Docker builds and containers of every project running in it end now. A new image is pulled first.":
    "실행 중인 엔진과 설정이 다르면 엔진을 다시 시작합니다. 엔진에서 실행 중인 모든 프로젝트의 Docker 빌드와 컨테이너가 바로 종료됩니다. 새 이미지는 먼저 내려받습니다.",
  "Agents keep running. Images, volumes and build cache are kept.":
    "에이전트는 계속 실행됩니다. 이미지, 볼륨, 빌드 캐시는 유지됩니다.",
  "The engine runs privileged on the host. Use only an image you trust with that.":
    "엔진은 호스트에서 특권 모드로 실행됩니다. 그 권한을 맡길 수 있는 이미지만 사용하세요.",
  "Compose override of services.dind": "services.dind의 Compose 오버라이드",
  "Changed on the host only: {options}.": "호스트에서만 변경 가능: {options}.",
  Allowed: "허용",
  "Manager installation": "Manager 설치",
  "Workspace root": "워크스페이스 루트",
  "Manager image": "Manager 이미지",
  "An installation with root {root} and image {image} was started and is not what runs. Run `cxz install` on the host to see why.":
    "루트 {root}, 이미지 {image}(으)로 시작한 설치가 현재 실행 중인 것과 다릅니다. 호스트에서 `cxz install`을 실행해 원인을 확인하세요.",
  "Projects can only be directories of the host inside the workspace root, and only those are given to the Manager. The Manager image is this installation's version; changing it is a version switch.":
    "프로젝트는 워크스페이스 루트 안의 호스트 디렉터리만 쓸 수 있고, Manager에도 그 디렉터리만 제공됩니다. Manager 이미지가 곧 이 설치의 버전이므로, 이미지를 바꾸는 것은 버전 전환입니다.",
  "Preview another workspace root": "다른 워크스페이스 루트 미리 보기",
  "Enter an absolute path without . and ...":
    ".이나 ..이 없는 절대 경로를 입력하세요.",
  "This is the root it has.": "현재 루트와 같습니다.",
  "These projects would be outside. Nothing of them is moved or deleted, but the Manager no longer sees their files: setting up or recreating their containers fails until the root covers them again.":
    "다음 프로젝트는 새 루트 밖에 놓입니다. 옮기거나 삭제하지는 않지만 Manager가 파일을 볼 수 없으므로, 루트가 다시 포함할 때까지 컨테이너를 만들거나 재생성할 수 없습니다.",
  "Projects outside the new root": "새 루트 밖의 프로젝트",
  "Every project of this installation stays inside it.":
    "이 설치의 모든 프로젝트가 새 루트 안에 있습니다.",
  "It takes a reinstallation on the host, which checks the path and that the Manager is its own. The Manager is replaced and this page reconnects; data and containers are kept.":
    "호스트에서 다시 설치해야 하며, 이때 경로와 Manager의 소유권을 확인합니다. Manager가 교체되고 이 페이지는 다시 연결됩니다. 데이터와 컨테이너는 유지됩니다.",
  "Replaces the Manager with the same image and the new root. Run it when no work is in progress.":
    "같은 이미지와 새 루트로 Manager를 교체합니다. 진행 중인 작업이 없을 때 실행하세요.",
  "Host helper": "호스트 도우미",
  "Remote access": "원격 접속",
  "The relay lets cxz on other machines reach this installation with a certificate. This page does not use it.":
    "릴레이를 켜면 다른 컴퓨터의 cxz가 인증서로 이 설치에 접속할 수 있습니다. 이 페이지는 릴레이를 사용하지 않습니다.",
  "Not set up": "설정 안 됨",
  "Root fingerprint": "루트 지문",
  "The relay is older than the Manager. Run `cxz expose up` on the host.":
    "릴레이가 Manager보다 이전 버전입니다. 호스트에서 `cxz expose up`을 실행하세요.",
  "Relay started.": "릴레이를 시작했습니다.",
  "Client certificates": "클라이언트 인증서",
  Revoked: "폐기됨",
  Expired: "만료됨",
  Valid: "유효함",
  Issued: "발급",
  "No client has a certificate.": "인증서를 받은 클라이언트가 없습니다.",
  "Where the relay listens and who gets in is decided on the host, where the installation's root key stays. Signing needs the client's request file.":
    "수신 주소와 접속 허용 대상은 설치의 루트 키가 있는 호스트에서 정합니다. 서명하려면 클라이언트의 요청 파일이 필요합니다.",
  "Sets the relay up, or moves it to another address.":
    "릴레이를 설정하거나 다른 주소로 옮깁니다.",
  "Lets a client in for 30 days.": "클라이언트의 접속을 30일 동안 허용합니다.",
  "Refuses a client's certificate from its next connection on.":
    "다음 연결부터 해당 클라이언트의 인증서를 거부합니다.",
  "Stop the relay": "릴레이 중지",
  "Relay stopped.": "릴레이를 중지했습니다.",
  "Every cxz client connected through the relay is disconnected, and none can connect until it is started again. Agents keep running, and certificates stay valid.":
    "릴레이로 연결된 모든 cxz 클라이언트의 연결이 끊기고, 다시 시작할 때까지 접속할 수 없습니다. 에이전트는 계속 실행되며 인증서도 유효합니다.",
  "Git and GitHub": "Git 및 GitHub",
  "Copies the host's Git configuration to every running project.":
    "호스트의 Git 설정을 실행 중인 모든 프로젝트에 복사합니다.",
  "Git configuration": "Git 설정",
  "The host's global configuration, from {count} files with those it includes.":
    "호스트의 전역 설정입니다(포함된 파일까지 {count}개).",
  "The host's global configuration, from 1 file.":
    "호스트의 전역 설정입니다(파일 1개).",
  "The host has no global Git configuration.":
    "호스트에 전역 Git 설정이 없습니다.",
  "It holds credentials in {names}, so it is copied from the host only, with `cxz gitconfig sync`.":
    "{names}에 인증 정보가 있어 호스트에서 `cxz gitconfig sync`로만 복사할 수 있습니다.",
  "Gets it when it starts next": "다음에 시작할 때 적용됨",
  "Running: gets it with the next copy": "실행 중: 다음 복사 때 적용됨",
  "No projects.": "프로젝트가 없습니다.",
  "Copied to 1 running project.": "실행 중인 프로젝트 1개에 복사했습니다.",
  "Copied to {count} running projects.":
    "실행 중인 프로젝트 {count}개에 복사했습니다.",
  "{count} failed, as shown.": "{count}개는 실패했으며 이유는 목록에 있습니다.",
  "1 more gets it when it starts.": "나머지 1개는 시작할 때 적용됩니다.",
  "{count} more get it when they start.":
    "나머지 {count}개는 시작할 때 적용됩니다.",
  "Copy Git configuration": "Git 설정 복사",
  "New Git commands use it at once; agents are not restarted. The settings of a container or repository still win.":
    "새로 실행하는 Git 명령부터 바로 적용되며 에이전트는 다시 시작하지 않습니다. 컨테이너나 저장소의 설정이 우선합니다.",
  "GitHub CLI login": "GitHub CLI 로그인",
  "Unknown user": "알 수 없는 사용자",
  "The host is not logged in with gh.":
    "호스트가 gh로 로그인되어 있지 않습니다.",
  "Copying the login hands its token to projects, which is done on the host. The token is never shown here.":
    "로그인을 복사하면 토큰이 프로젝트에 전달되므로 호스트에서만 할 수 있습니다. 토큰은 여기에 표시되지 않습니다.",
  "Copies the host's gh logins to every running project; the others get them when they start.":
    "호스트의 gh 로그인을 실행 중인 모든 프로젝트에 복사합니다. 나머지는 시작할 때 받습니다.",
  'Host settings are read-only here. To change them from the web, add "host_changes": true to web.json on the installation\'s host and run the command below. A browser session is easier to steal than a shell on the host, so this is off by default.':
    '여기서는 호스트 설정을 볼 수만 있습니다. 웹에서 바꾸려면 설치된 호스트의 web.json에 "host_changes": true를 추가하고 아래 명령을 실행하세요. 브라우저 세션은 호스트의 셸보다 탈취되기 쉬워서 기본값은 꺼짐입니다.',
  "Applies web.json and replaces this page's server. Everyone signs in again; agents keep running.":
    "web.json을 적용하고 이 페이지의 서버를 교체합니다. 모두 다시 로그인해야 하며, 에이전트는 계속 실행됩니다.",
  "This gateway does not provide host settings.":
    "이 게이트웨이는 호스트 설정을 제공하지 않습니다.",
  "This host does not provide this setting.":
    "이 호스트는 이 설정을 제공하지 않습니다.",
  "Invalid host settings response.":
    "호스트 설정 응답 형식이 올바르지 않습니다.",
  "The gateway has no access to its host's files. Keep this running there to see and change host settings.":
    "게이트웨이는 호스트의 파일에 접근할 수 없습니다. 호스트 설정을 보고 바꾸려면 그 호스트에서 이 명령을 계속 실행해 두세요.",
  "Serves this host's settings to the gateway.":
    "이 호스트의 설정을 게이트웨이에 제공합니다.",
  "Automatic updates": "자동 업데이트",
  "Pauses automatic updates; enable resumes them.":
    "자동 업데이트를 일시 중지합니다. enable로 다시 켭니다.",
  "Automatic updates are on.": "자동 업데이트를 켰습니다.",
  Paused: "일시 중지됨",
  "Last checked": "마지막 확인",
  Never: "없음",
  "Last result": "마지막 결과",
  "Pinned to {version}, so nothing updates by itself. Unpin it on the host with cxz use --unpin.":
    "{version}에 고정되어 있어 자동으로 업데이트되지 않습니다. 호스트에서 cxz use --unpin으로 고정을 해제하세요.",
  "This installation was made with CXZ_AUTO_UPDATE off, which only installing it again on the host changes.":
    "이 설치는 CXZ_AUTO_UPDATE를 끈 상태로 만들어졌습니다. 호스트에서 다시 설치해야만 바꿀 수 있습니다.",
  "The channel, the version and applying an update are chosen on the host.":
    "채널과 버전 선택, 업데이트 적용은 호스트에서 합니다.",
  "Pause automatic updates": "자동 업데이트 일시 중지",
  "Resume automatic updates": "자동 업데이트 다시 켜기",
  "A new version on the channel is then installed by itself. It restarts the Manager and agents once their sessions are idle, and running work is waited for.":
    "채널에 새 버전이 나오면 자동으로 설치됩니다. 세션이 유휴 상태가 되면 Manager와 에이전트를 다시 시작하며, 실행 중인 작업은 끝날 때까지 기다립니다.",
  "Every change is recorded on the host. Switching the version, logins, keys, certificates and uninstalling stay on the host.":
    "모든 변경은 호스트에 기록됩니다. 버전 전환, 로그인, 키, 인증서, 제거는 호스트에서만 할 수 있습니다.",
  "Record of changes": "변경 기록",
  "Failed ({status})": "실패({status})",
  "Refused ({status})": "거부됨({status})",
  "No change was asked for yet.": "아직 요청된 변경이 없습니다.",
  "Shows more of them. They stay when the gateway is replaced.":
    "더 많은 기록을 표시합니다. 게이트웨이를 교체해도 남습니다.",
  "Saved in web.json and not applied yet: {names}. Run `cxz web up` on the host to apply it.":
    "web.json에 저장되었지만 아직 적용되지 않음: {names}. 호스트에서 `cxz web up`을 실행하면 적용됩니다.",
  "Check again": "다시 확인",
  "Files for agents": "에이전트용 파일",
  "Edits or creates a file in the shared directory.":
    "공유 디렉터리의 파일을 편집하거나 만듭니다.",
  "Copies a file or directory of the host to agents.":
    "호스트의 파일이나 디렉터리를 에이전트에 복사합니다.",
  "Stops copying. Files that agents already have stay.":
    "복사를 중단합니다. 에이전트가 이미 가진 파일은 남습니다.",
  "Saved on the host, but not given to the Manager. Publish again. {error}":
    "호스트에 저장했지만 Manager에 전달하지 못했습니다. 다시 게시하세요. {error}",
  "Files in the installation's shared directory are copied to agents by the mappings below. An agent gets them when it starts next; the running ones keep what they have.":
    "설치의 공유 디렉터리에 있는 파일은 아래 매핑에 따라 에이전트에 복사됩니다. 에이전트는 다음에 시작할 때 받으며, 실행 중인 에이전트는 지금 가진 파일을 그대로 씁니다.",
  "Shared files": "공유 파일",
  "{bytes} bytes": "{bytes}바이트",
  "Copied to agents": "에이전트에 복사됨",
  "Not copied by any mapping": "복사하는 매핑 없음",
  "Edit {name}": "{name} 편집",
  "Delete {name}": "{name} 삭제",
  "No shared files.": "공유 파일이 없습니다.",
  "There are more files than this list shows.":
    "이 목록에 표시되지 않은 파일이 더 있습니다.",
  "Links and special files are not copied: {names}":
    "링크와 특수 파일은 복사되지 않습니다: {names}",
  Mappings: "매핑",
  "From {source}": "원본: {source}",
  "Every agent": "모든 에이전트",
  "Outside the shared directory": "공유 디렉터리 밖",
  "No mappings.": "매핑이 없습니다.",
  "New file": "새 파일",
  "Add mapping": "매핑 추가",
  "Published the files as they are on the host now.":
    "호스트의 현재 파일을 게시했습니다.",
  "Publish again": "다시 게시",
  "Mapping a file from elsewhere on the host is done there with `cxz config files add`: from here it would hand any file of the host to an agent.":
    "공유 디렉터리 밖의 파일은 호스트에서 `cxz config files add`로 매핑합니다. 여기서 허용하면 호스트의 아무 파일이나 에이전트에 넘길 수 있기 때문입니다.",
  "Saved {name}.": "{name}을(를) 저장했습니다.",
  "Mapping added.": "매핑을 추가했습니다.",
  "Deleted {name}.": "{name}을(를) 삭제했습니다.",
  "The file is deleted from the host. Copies that agents already have stay.":
    "호스트에서 파일을 삭제합니다. 에이전트가 이미 가진 복사본은 남습니다.",
  "Remove the mapping": "매핑 제거",
  "Mapping removed.": "매핑을 제거했습니다.",
  "New shared file": "새 공유 파일",
  "Path in the shared directory": "공유 디렉터리 안의 경로",
  "This is not a text file. It is saved as it is.":
    "텍스트 파일이 아닙니다. 내용은 그대로 저장됩니다.",
  Contents: "내용",
  "Files that agents get are read by them and by whoever uses their projects. Keep passwords and keys out.":
    "에이전트에 복사된 파일은 에이전트와 그 프로젝트를 쓰는 사람이 읽을 수 있습니다. 비밀번호나 키를 넣지 마세요.",
  "File or directory in the shared directory":
    "공유 디렉터리 안의 파일 또는 디렉터리",
  "Empty is all of it": "비워 두면 전체",
  "Destination in the container": "컨테이너 안의 대상 경로",
  "A destination starts with ${AGENT_CONFIG_DIR}/, ${SESSION_HOME}/ or ${WORKSPACE}/, or is an absolute path in the container. One that is mapped already for the same agent is replaced.":
    "대상 경로는 ${AGENT_CONFIG_DIR}/, ${SESSION_HOME}/, ${WORKSPACE}/로 시작하거나 컨테이너의 절대 경로여야 합니다. 같은 에이전트에 이미 매핑된 경로는 교체됩니다.",
  "Mode, image and override belong to settings.jsonc on the installation's host, and `cxz docker up` publishes them from there. A change saved here would be overwritten, so edit them with `cxz edit` on that host.":
    "모드, 이미지, 오버라이드는 설치된 호스트의 settings.jsonc에 있고 `cxz docker up`이 거기서 적용합니다. 여기서 저장해도 덮어쓰이므로 그 호스트에서 `cxz edit`로 바꾸세요.",
  "Installation files": "설치 설정 파일",
  "Compose override": "Compose 오버라이드",
  "Installation files are shown for the selected host connection only.":
    "설치 설정 파일은 선택한 호스트 연결에서만 볼 수 있습니다.",
  "This gateway does not show installation files.":
    "이 게이트웨이는 설치 설정 파일을 보여주지 않습니다.",
  "This is the built-in template.": "내장 템플릿입니다.",
  "This is a binary file.": "바이너리 파일입니다.",
  "To change the template, edit the devcontainer directory beside settings.jsonc on the installation's host. The next `cxz up` there applies it.":
    "템플릿을 바꾸려면 설치 호스트에서 settings.jsonc 옆의 devcontainer 디렉터리를 편집하세요. 그 호스트에서 다음에 `cxz up`을 실행할 때 적용됩니다.",
  "To change this file, run `cxz edit docker-compose` on the installation's host.":
    "이 파일을 바꾸려면 설치 호스트에서 `cxz edit docker-compose`를 실행하세요.",
  "Default devcontainer template": "기본 devcontainer 템플릿",
  "Enter a new relative file path.": "새 파일의 상대 경로를 입력하세요.",
  "New file path": "새 파일 경로",
  "Add file": "파일 추가",
  "This binary file will be preserved when you apply changes.":
    "변경을 적용해도 이 바이너리 파일은 보존됩니다.",
  "Changes take effect when project containers are created or recreated.":
    "변경 사항은 프로젝트 컨테이너를 생성하거나 재생성할 때 적용됩니다.",
  "A connection reaches one installation and every project on it.":
    "연결 하나는 설치본 하나와 그 안의 모든 프로젝트에 닿습니다.",
  Target: "대상",
  Transport: "전송",
  default: "기본",
  "served this page": "이 페이지를 제공",
  "through this hub": "이 허브를 거쳐",
  "Current model": "현재 모델",
  "Configured model": "생성 시 모델",
  Environment: "환경",
  "Container workspace": "컨테이너 작업 공간",
  "Remote user": "원격 사용자",
  "Git branch": "Git 브랜치",
  Provisioning: "프로비저닝",
  "Container name": "컨테이너 이름",
  "Container ID": "컨테이너 ID",
  "Provision attempts": "프로비저닝 시도",
  "Session overview": "세션 현황",
  Idle: "대기",
  Interrupted: "중단됨",
  Stopped: "정지됨",
  Unknown: "알 수 없음",
  Running: "실행 중",
  Remove: "제거",
  "Makes the project run: the container it already has, or a new one built from its configuration, which takes minutes. Agents stay stopped until a session is resumed.":
    "프로젝트를 실행 상태로 만듭니다: 이미 있는 컨테이너를 시작하거나, 없으면 설정에서 새로 만듭니다(몇 분 걸립니다). 에이전트는 세션을 재개할 때까지 정지 상태입니다.",
  Erase: "지우기",
  "Erase project": "프로젝트 지우기",
  "Erase permanently": "영구히 지우기",
  "Start the project container and its runtime.":
    "프로젝트 컨테이너와 런타임을 시작합니다.",
  "Remove the project container, keeping everything else.":
    "프로젝트 컨테이너를 제거하고 나머지는 유지합니다.",
  Start: "시작",
  "Start project": "프로젝트 시작",
  "Trust configuration": "구성 신뢰",
  "Trust and start": "신뢰하고 시작",
  "This project's devcontainer configuration asks for access beyond its container. Start it only if you trust this configuration.":
    "이 프로젝트의 devcontainer 구성이 컨테이너 밖의 권한을 요청합니다. 이 구성을 신뢰할 때만 시작하세요.",
  "You will be asked again if the configuration changes.":
    "구성이 바뀌면 다시 확인합니다.",
  "Host path": "호스트 경로",
  "Runs on the host": "호스트에서 실행",
  "Host's Docker": "호스트의 Docker",
  Privileges: "추가 권한",
  "Host namespace": "호스트 네임스페이스",
  "Other data": "다른 데이터",
  "Cannot be judged": "판단할 수 없음",
  "Remove container": "컨테이너 제거",
  "Stops the project container and all its sessions. The container is kept, so starting it again takes seconds.":
    "프로젝트 컨테이너와 모든 세션을 정지합니다. 컨테이너는 남겨 두므로 다시 시작하는 데 몇 초면 됩니다.",
  "Starts the container this project already has, and its runtime. Agents stay stopped until a session is resumed.":
    "이 프로젝트가 이미 가진 컨테이너와 런타임을 시작합니다. 에이전트는 세션을 재개할 때까지 정지 상태로 둡니다.",
  "Removes the project container. The project, its sessions, conversation history and volumes are retained; starting again builds a new container.":
    "프로젝트 컨테이너를 제거합니다. 프로젝트·세션·대화 기록·볼륨은 유지되며, 다시 시작하면 새 컨테이너를 만듭니다.",
  "No container": "컨테이너 없음",
  "Not started": "시작되지 않음",
  "Turn interrupted": "턴이 중단됨",
  "Turn failed": "턴이 실패함",
  "Waiting for input": "입력 대기",
  "Project tasks": "프로젝트 작업",
  "Open task board": "작업 보드 열기",
  "No outstanding tasks": "남은 작업 없음",
  "{count} more tasks": "작업 {count}개 더 보기",
  "Select a session to inspect its activity and settings.":
    "활동과 설정을 확인할 세션을 선택하세요.",
  Unavailable: "사용할 수 없음",
  "Detached HEAD": "분리된 HEAD",
  "Not a Git workspace": "Git 작업 공간이 아님",
  "Project is not running": "프로젝트가 실행 중이 아님",
  Diagnostics: "진단 정보",
  "Open conversation": "대화 열기",
  "Loading recent activity…": "최근 활동 불러오는 중…",
  "No pending requests": "대기 중인 요청 없음",
  "Queued message": "대기 메시지",
  "Recent activity": "최근 활동",
  "No recent activity": "최근 활동 없음",
  "Recent errors": "최근 오류",
  "No errors in recent records": "최근 기록에 오류 없음",
  "Activity and errors show only the latest records. Unreported metrics are shown as —.":
    "활동과 오류는 최근 기록만 표시합니다. 보고되지 않은 메트릭은 —로 표시합니다.",
  You: "나",
  Todo: "할 일",
  "In progress": "진행 중",
  Waiting: "대기 중",
  "Loading tasks…": "작업 불러오는 중…",
  "Session unavailable": "세션을 사용할 수 없음",
  "Previous run": "이전 실행",
  "Session stopped": "정지된 세션",
  Close: "닫기",
  Actions: "작업",
  "Add session": "세션 추가",
  Information: "정보",
  "About {label}": "{label} 설명",
  "Status and current step of preparing the project container and workspace.":
    "프로젝트 컨테이너와 워크스페이스 준비 작업의 상태 및 현재 단계를 표시합니다.",
  "Project identifier used in API calls and links. Stored as runtime_id, separately from the database UUID and container ID.":
    "API 호출과 링크에서 사용하는 프로젝트 식별자입니다. DB의 runtime_id 컬럼에 저장되며 UUID 기본 키 및 컨테이너 ID와는 별개입니다.",
  Description: "설명",
  Configuration: "설정",
  selected: "선택됨",
  "{count} selected": "{count}개 선택됨",
  "Selected session actions": "선택한 세션 작업",
  "Controls for {name}": "{name} 제어",
  "Restart sessions": "세션 재시작",
  "Stop sessions": "세션 정지",
  "{count} sessions will be affected.": "세션 {count}개에 적용됩니다.",
  "Sessions already stopped are skipped.": "이미 정지된 세션은 제외됩니다.",
  "Some actions failed. Successful actions will not be repeated. Check session status before retrying.":
    "일부 작업이 실패했습니다. 성공한 작업은 반복하지 않습니다. 재시도 전에 세션 상태를 확인하세요.",
  "This session will be affected.": "이 세션에 적용됩니다.",
  "Permanently deletes these sessions and their stored data. This cannot be undone.":
    "이 세션들과 저장된 데이터를 영구 삭제합니다. 이 작업은 되돌릴 수 없습니다.",
  Refresh: "새로고침",
  "Recent session": "최근 활동 세션",
  "Last activity": "마지막 활동",
  "{state}, runtime update pending": "{state}, 런타임 업데이트 대기",
  "Its cxz runtime is older than the manager's and is replaced when the project next starts.":
    "cxz 런타임이 매니저보다 오래되어 프로젝트가 다음에 시작될 때 교체됩니다.",
  "The project container is running.": "프로젝트 컨테이너가 실행 중입니다.",
  "The project container exists and has not been started.":
    "프로젝트 컨테이너가 생성되었지만 아직 시작되지 않았습니다.",
  Asleep: "잠자는 중",
  "The project was idle and is asleep. Its data is retained. Resuming a session or opening a terminal starts it again.":
    "프로젝트가 유휴 상태여서 잠들었습니다. 데이터는 유지됩니다. 세션을 재개하거나 터미널을 열면 다시 시작됩니다.",
  "The project container is stopped. Its data is retained.":
    "프로젝트 컨테이너가 정지되어 있습니다. 데이터는 유지됩니다.",
  "This project has no container.": "이 프로젝트에는 컨테이너가 없습니다.",
  "The container state is unavailable.": "컨테이너 상태를 확인할 수 없습니다.",
  "Selected project actions": "선택한 프로젝트 작업",
  "Stop projects": "프로젝트 정지",
  "Start projects": "프로젝트 시작",
  "Remove containers": "컨테이너 제거",
  "Erase projects": "프로젝트 삭제",
  "Stops the selected project containers and all their sessions. Their data is retained.":
    "선택한 프로젝트 컨테이너와 모든 세션을 정지합니다. 데이터는 유지됩니다.",
  "Starts the selected project containers, creating missing containers from their configuration. Agents remain stopped.":
    "선택한 프로젝트의 컨테이너를 시작합니다. 컨테이너가 없다면 설정에 따라 생성하며 에이전트는 정지 상태로 유지됩니다.",
  "Removes the selected project containers. Projects, sessions, history and volumes are retained.":
    "선택한 프로젝트의 컨테이너를 제거합니다. 프로젝트, 세션, 대화 기록과 볼륨은 유지됩니다.",
  "Permanently deletes the selected projects and their owned data. This cannot be undone.":
    "선택한 프로젝트와 소유 데이터를 영구 삭제합니다. 되돌릴 수 없습니다.",
  "Some project actions failed. Successful projects will not be retried.":
    "일부 프로젝트 작업이 실패했습니다. 성공한 프로젝트는 다시 실행하지 않습니다.",
  Errors: "오류",
  Count: "횟수",
  "Last seen": "최근 발생",
  "Error details": "오류 상세",
  Connection: "연결",
  All: "전체",
  "Add project": "프로젝트 추가",
  "Project details": "프로젝트 상세 정보",
  "Unsupported project runtime": "지원하지 않는 프로젝트 런타임입니다.",
  "The installation did not report a project runtime.":
    "이 설치 환경에서 프로젝트 런타임 정보를 받지 못했습니다.",
  "Workspace path": "워크스페이스 경로",
  "Display name": "표시 이름",
  "Effective configuration": "적용된 구성",
  "Change configuration": "구성 변경",
  "Found automatically": "자동으로 찾음",
  "Set when a Kubernetes project is added.":
    "Kubernetes 프로젝트를 추가할 때 정해집니다.",
  "Set when a Kubernetes project is added. Only its CPU and memory can be changed.":
    "Kubernetes 프로젝트를 추가할 때 정해집니다. CPU와 메모리만 바꿀 수 있습니다.",
  "CPU and memory": "CPU와 메모리",
  "Change CPU and memory": "CPU와 메모리 변경",
  Resource: "리소스",
  "Next pod": "다음 Pod",
  "Pod now": "현재 Pod",
  Inherited: "상속",
  "from {source}": "출처: {source}",
  "the limit": "한도",
  Requests: "요청량",
  Limits: "한도",
  "The installation's": "설치의 값",
  "The project's own": "프로젝트의 값",
  "The pod has these values.": "Pod에 이 값이 적용되어 있습니다.",
  "There is no pod now. The next one gets these values.":
    "지금은 Pod가 없습니다. 다음 Pod에 이 값이 적용됩니다.",
  "The pod has other values. It may be possible to give it these without a restart.":
    "Pod의 값이 다릅니다. 다시 시작하지 않고 적용할 수 있을지도 모릅니다.",
  "The pod asks for these values and its node has not given them yet.":
    "Pod가 이 값을 요청했고, 노드가 아직 적용하지 않았습니다.",
  "The pod asks for these values, and its node has no room for them now. The node gives them once there is room. Ask for less, or replace the pod so that it can go to another node, where its volume allows that.":
    "Pod가 이 값을 요청했지만 지금은 노드에 여유가 없습니다. 여유가 생기면 노드가 적용합니다. 값을 줄이거나, 볼륨이 허용한다면 다른 노드로 갈 수 있도록 Pod를 교체하세요.",
  "The pod's node is not able to give these values. Ask for less, or replace the pod so that it can go to another node, where its volume allows that.":
    "Pod가 있는 노드는 이 값을 줄 수 없습니다. 값을 줄이거나, 볼륨이 허용한다면 다른 노드로 갈 수 있도록 Pod를 교체하세요.",
  "The cluster does not allow these values, for a new pod neither. Ask for less, or have the namespace's quota, limit range or policy changed.":
    "클러스터가 이 값을 허용하지 않으며, 새 Pod도 마찬가지입니다. 값을 줄이거나 네임스페이스의 ResourceQuota, LimitRange 또는 정책을 바꿔 달라고 하세요.",
  "cxz may not resize pods, because its Role is from an older manifest. Apply the installation's manifests again, or replace the pod.":
    "cxz의 Role이 이전 매니페스트의 것이어서 Pod의 크기를 바꿀 권한이 없습니다. 설치 매니페스트를 다시 적용하거나 Pod를 교체하세요.",
  "This cluster cannot change a pod that runs, which takes Kubernetes 1.33 or later. Replace the pod.":
    "이 클러스터는 실행 중인 Pod를 바꿀 수 없습니다. Kubernetes 1.33 이상이 필요합니다. Pod를 교체하세요.",
  "The project uses more memory than the new limit, so the node keeps the old one and tries again. Stop what uses it, raise the limit, or replace the pod.":
    "프로젝트가 새 제한보다 많은 메모리를 쓰고 있어, 노드가 이전 제한을 유지하며 다시 시도합니다. 메모리를 쓰는 작업을 멈추거나, 제한을 올리거나, Pod를 교체하세요.",
  "The pod cannot get these values while it runs. It has to be replaced.":
    "실행 중인 Pod에는 이 값을 적용할 수 없습니다. Pod를 교체해야 합니다.",
  "Reason: {reason}": "이유: {reason}",
  "cxz replaces the pod once the project is idle, unless it gets these values before.":
    "그 전에 값이 적용되지 않으면, 프로젝트가 유휴 상태가 될 때 cxz가 Pod를 교체합니다.",
  "cxz tries again from time to time. It does not replace the pod, since a new one would be refused as well.":
    "cxz가 가끔 다시 시도합니다. 새 Pod도 거부되므로 Pod를 교체하지는 않습니다.",
  "cxz tries again from time to time.": "cxz가 가끔 다시 시도합니다.",
  "Apply to the running pod": "실행 중인 Pod에 적용",
  "Replace when idle": "유휴 상태일 때 교체",
  "Replace now": "지금 교체",
  "Do not replace": "교체하지 않기",
  "Replace the pod now?": "지금 Pod를 교체할까요?",
  "Running turns, commands and terminals of this project are interrupted. Its files stay, and the sessions that are running are resumed in the new pod.":
    "이 프로젝트에서 실행 중인 턴, 명령, 터미널이 중단됩니다. 파일은 그대로 남고, 실행 중인 세션은 새 Pod에서 다시 시작됩니다.",
  "Values of the project's own replace both of the installation's: one left empty is not set. The pod that runs now gets these values without a restart where Kubernetes can do that; otherwise it keeps what it has until you replace it.":
    "프로젝트의 값은 설치의 두 값을 모두 대신합니다. 비워 둔 값은 설정되지 않습니다. Kubernetes가 할 수 있으면 지금 실행 중인 Pod에 다시 시작하지 않고 적용하고, 할 수 없으면 교체할 때까지 기존 값을 유지합니다.",
  "Whether the pod has these values is not known.":
    "Pod에 이 값이 적용되어 있는지 알 수 없습니다.",
  "What cxz wrote when it last built this project's container. Edits made since then to the project's files, the Compose override or the default template take effect when the container is recreated.":
    "cxz가 이 프로젝트의 컨테이너를 마지막으로 만들 때 기록한 구성입니다. 그 뒤에 프로젝트 파일, Compose override, 기본 템플릿을 수정한 내용은 컨테이너를 다시 만들 때 적용됩니다.",
  "There is nothing to show until the project has been started once.":
    "프로젝트를 한 번 시작하기 전에는 표시할 구성이 없습니다.",
  "This container was built from the installation's default template.":
    "이 컨테이너는 설치의 기본 템플릿으로 만들어졌습니다.",
  "No single configuration file of the project's own was found. The installation's default template is used, unless the project has several files and none was chosen.":
    "프로젝트에서 사용할 구성 파일을 하나로 정하지 못했습니다. 구성 파일이 여러 개인데 선택하지 않은 경우가 아니라면 설치의 기본 템플릿을 사용합니다.",
  "Files in the workspace": "워크스페이스의 파일",
  "Choose a file": "파일 선택",
  "Looking for devcontainer files…": "devcontainer 파일을 찾는 중…",
  "Files can be listed only while the project is running. Enter a path relative to the workspace.":
    "파일 목록은 프로젝트가 실행 중일 때만 볼 수 있습니다. 워크스페이스 기준 상대 경로를 입력하세요.",
  "The workspace could not be listed. Enter a path relative to the workspace.":
    "워크스페이스의 파일 목록을 가져오지 못했습니다. 워크스페이스 기준 상대 경로를 입력하세요.",
  "The path is relative to the workspace.":
    "워크스페이스 기준 상대 경로입니다.",
  "Enter the path of a devcontainer.json file.":
    "devcontainer.json 파일의 경로를 입력하세요.",
  "The container is removed and a new one is built from this file, which can take minutes. The project is started and all its sessions are stopped. Keep this page open until it finishes.":
    "컨테이너를 삭제하고 이 파일로 새로 만듭니다. 몇 분 걸릴 수 있습니다. 프로젝트가 시작되고 모든 세션은 중지됩니다. 끝날 때까지 이 페이지를 열어 두세요.",
  "Lost: running work, and everything written only inside the container, such as packages installed by hand. Kept: the workspace, sessions, conversation history and volumes.":
    "사라지는 것: 실행 중인 작업과 직접 설치한 패키지처럼 컨테이너 안에만 기록된 모든 내용. 유지되는 것: 워크스페이스, 세션, 대화 기록, 볼륨.",
  "The configuration changed after you were asked. This is what it asks for now.":
    "확인한 뒤에 구성이 바뀌었습니다. 지금 요청하는 내용은 다음과 같습니다.",
  "The previous container has been removed. If you stop here, the project stays stopped until you start it.":
    "이전 컨테이너는 삭제되었습니다. 여기서 그만두면 프로젝트를 시작할 때까지 중지된 상태로 남습니다.",
  "This project has no container. One is built from this file, which can take minutes, and the project is started. Keep this page open until it finishes.":
    "이 프로젝트에는 컨테이너가 없습니다. 이 파일로 컨테이너를 만들고 프로젝트를 시작합니다. 몇 분 걸릴 수 있으니 끝날 때까지 이 페이지를 열어 두세요.",
  "Start with this file": "이 파일로 시작",
  "Recreate container": "컨테이너 다시 만들기",
  "Devcontainer configuration": "Devcontainer 설정",
  "Kubernetes settings": "Kubernetes 설정",
  "Kubernetes project YAML": "Kubernetes 프로젝트 YAML",
  Form: "폼",
  Edit: "편집",
  "Container image": "컨테이너 이미지",
  "Container user": "컨테이너 사용자",
  "Storage capacity": "저장 공간 용량",
  "CPU request": "CPU 요청량",
  "Memory request": "메모리 요청량",
  "CPU limit": "CPU 한도",
  "Memory limit": "메모리 한도",
  "Dockerfile path": "Dockerfile 경로",
  "Build context": "빌드 컨텍스트",
  "Invalid Kubernetes settings. Edit the YAML to continue.":
    "Kubernetes 설정이 올바르지 않습니다. YAML을 수정한 뒤 계속하세요.",
  "Request ID": "요청 ID",
  Code: "코드",
  Method: "메서드",
  Stale: "오래됨",
  "Open errors page": "오류 페이지 열기",
  "{count} active errors": "활성 오류 {count}개",
  "Close errors": "오류 닫기",
  "Error status": "오류 상태",
  "Error list": "오류 목록",
  "Scroll errors": "오류 스크롤",
  "No active errors": "활성 오류 없음",
  "No error history": "오류 기록 없음",
  History: "기록",
  Resolved: "해결됨",
  Dismissed: "확인 후 닫음",
  Dismiss: "확인 후 닫기",
  "Dismiss all": "모두 확인 후 닫기",
  occurrences: "회 발생",
  "First seen": "처음 발생",
  "Clear history": "기록 지우기",
  "Invalid terminal response": "잘못된 터미널 응답",
  Active: "활성",
  "Auxiliary AI": "보조 AI",
  Accounts: "계정",
  "Configure server-side helpers. Changes are saved to this server, separately from settings.json.":
    "서버의 보조 AI를 설정합니다. 변경사항은 settings.json과 별도로 이 서버에 저장됩니다.",
  "The result may be unknown after a disconnect; inspect the conversation before retrying.":
    "연결이 끊긴 경우 작업 결과가 불확실할 수 있습니다. 다시 시도하기 전에 대화 내용을 확인하세요.",
  "Could not confirm the fork. {error} Check the session list before retrying.":
    "Fork 결과를 확인하지 못했습니다. {error} 다시 시도하기 전에 세션 목록을 확인하세요.",
  "Fork failed. {error}": "Fork에 실패했습니다. {error}",
  "Change account": "계정 바꾸기",
  Change: "바꾸기",
  "Stop and change": "중지하고 바꾸기",
  "Choose an account": "계정 선택",
  "Could not change the account. Check session status before retrying.":
    "계정을 바꾸지 못했습니다. 다시 시도하기 전에 세션 상태를 확인하세요.",
  "The conversation, its history and its settings stay with this session. The new account may ask you to log in before the session runs again.":
    "대화와 기록, 설정은 이 세션에 그대로 남습니다. 세션을 다시 실행하기 전에 새 계정으로 로그인해야 할 수 있습니다.",
  "Any work in progress stops. The session starts again after the account changes.":
    "진행 중인 작업은 중단됩니다. 계정을 바꾼 뒤 세션을 다시 시작합니다.",
  "Account changed. Could not start the session. {error}":
    "계정을 바꿨습니다. 세션을 다시 시작하지 못했습니다. {error}",
  "Checking login…": "로그인 확인 중…",
  "A login is saved for this account as of now. Whether the provider still accepts it is not checked.":
    "현재 이 계정에 저장된 로그인이 있습니다. 제공자가 이 로그인을 계속 받아들이는지는 확인하지 않았습니다.",
  "This account needs a login. If you change now, the running work stops and the session cannot start again until you log in.":
    "이 계정은 로그인이 필요합니다. 지금 바꾸면 진행 중인 작업이 중단되고, 로그인할 때까지 세션을 다시 시작할 수 없습니다.",
  "This account needs a login. The session cannot start with it until you log in.":
    "이 계정은 로그인이 필요합니다. 로그인할 때까지 이 계정으로 세션을 시작할 수 없습니다.",
  "This account logs in for each session, so whether this session will ask for a login cannot be checked here.":
    "이 계정은 세션마다 로그인하므로, 이 세션에 로그인이 필요한지 여기서 확인할 수 없습니다.",
  "Could not check whether this account is logged in. The session may not start until you log in.":
    "이 계정의 로그인 상태를 확인하지 못했습니다. 로그인할 때까지 세션이 시작되지 않을 수 있습니다.",
  "No other account is registered for this agent.":
    "이 에이전트에 등록된 다른 계정이 없습니다.",
  "Shared accounts are preserved. A workspace folder on the host is kept; a Kubernetes project's workspace is on its own volume and is deleted with it.":
    "공용 계정은 보존됩니다. 호스트의 워크스페이스 폴더는 남지만, Kubernetes 프로젝트의 워크스페이스는 자체 볼륨에 있어 함께 삭제됩니다.",
  "Pinned by its first login": "첫 로그인으로 고정됨",
  "Pinned by the next login": "다음 로그인으로 고정됨",
  Unpin: "고정 해제",
  Retired: "사용 중지됨",
  "No new session or login can use this account. Its sessions are kept.":
    "새 세션과 로그인에 이 계정을 쓸 수 없습니다. 기존 세션은 그대로 남습니다.",
  "A login that reaches a different provider account is refused. Unpin first to change which account this one uses.":
    "다른 공급자 계정으로 이어지는 로그인은 거절됩니다. 이 계정이 쓰는 공급자 계정을 바꾸려면 먼저 고정을 해제하세요.",
  "Which provider account a login reaches is decided by the provider. The next one is remembered, and later logins have to match it.":
    "로그인이 어느 공급자 계정으로 이어지는지는 공급자가 정합니다. 다음 로그인의 계정을 기억해 두고, 이후 로그인은 그 계정과 같아야 합니다.",
  "Could not unpin this account.": "이 계정의 고정을 해제하지 못했습니다.",
  "A provider account can only be unpinned, not chosen by hand.":
    "공급자 계정은 손으로 지정할 수 없고 고정 해제만 할 수 있습니다.",
  Size: "크기",
  "Conversation: {value}": "대화: {value}",
  "Provider transcripts: {value}": "공급자 전사: {value}",
  "Agent files: {value}": "에이전트 파일: {value}",
  "All connections": "모든 연결",
  Scope: "범위",
  "Usage toolbar": "사용량 도구 모음",
  "Usage of all connections": "모든 연결의 사용량",
  "Usage by connection": "연결별 사용량",
  "Usage by account": "계정별 사용량",
  "Conversation usage": "대화 사용량",
  "Recent 30 days": "최근 30일",
  "Daily statistics": "일별 통계",
  "Input tokens": "입력 토큰",
  "Output tokens": "출력 토큰",
  "Finished turns": "완료한 턴",
  "Token reports": "토큰 보고",
  "Cost reports": "비용 보고",
  "Reported cost": "보고된 비용",
  "Turns with reported token usage.": "토큰 사용량이 보고된 턴입니다.",
  "Turns with a reported cost.": "비용이 보고된 턴입니다.",
  "Not reported": "보고되지 않음",
  "More turns": "턴 많음",
  "Color intensity: finished turns per day": "색 농도: 하루에 완료한 턴",
  "{date} (UTC): {count} finished turns": "{date} (UTC): 완료한 턴 {count}개",
  "Partial total: {count} of {total} connections. Not counted: {names}.":
    "부분 합계: 연결 {total}개 중 {count}개. 포함하지 않은 연결: {names}.",
  "Without an installation ID: {names}. If two connections lead to one of these, it is counted twice. A newer cxz reports the ID.":
    "설치본 ID를 알 수 없는 연결: {names}. 두 연결이 같은 설치본으로 이어지면 두 번 셉니다. 최신 cxz는 ID를 알려줍니다.",
  "Still waiting for: {names}.": "응답을 기다리는 연결: {names}.",
  "Daily activity is without {name}: {reason}":
    "일별 활동에 {name} 연결이 빠져 있습니다: {reason}",
  "The same installation, counted once": "같은 설치본이므로 한 번만 셉니다",
  "An account kept at the hub is one row over all of its nodes. Any other is its node's own and is not added to others, even under the same name.":
    "허브가 보관하는 계정은 모든 노드를 한 행으로 합칩니다. 그 밖의 계정은 각 노드의 것이므로 이름이 같아도 합치지 않습니다.",
  "The hub did not say which accounts it keeps, so some may be listed for each node: {reason}":
    "허브가 어떤 계정을 보관하는지 확인할 수 없어 일부 계정이 노드마다 따로 표시될 수 있습니다: {reason}",
  "{name} has {count} more accounts than are listed.":
    "{name}에는 표시하지 않은 계정이 {count}개 더 있습니다.",
  "It has {count} more accounts than it lists.":
    "목록에 없는 계정이 {count}개 더 있습니다.",
  "Only on {name}": "{name}에만 있음",
  "No registered account": "등록되지 않은 계정",
  "Incomplete: {count} of {total} nodes, without {names}":
    "불완전: 노드 {total}개 중 {count}개, {names} 제외",
  "Accounts of {name} are unavailable: {reason}":
    "{name} 연결의 계정을 확인할 수 없습니다: {reason}",
  "Unavailable: {reason}": "확인 불가: {reason}",
  "No answer within {seconds} seconds.": "{seconds}초 안에 응답이 없습니다.",
  "This version of cxz does not report usage. Update it.":
    "이 버전의 cxz는 사용량을 알려주지 않습니다. 업데이트하세요.",
  "Refused: {reason}": "거절됨: {reason}",
  "The answer has no usage in it.": "응답에 사용량이 없습니다.",
  Skills: "스킬",
  Skill: "스킬",
  "Skill activation": "스킬 활성화",
  "MCP servers": "MCP 서버",
  "MCP server": "MCP 서버",
  "MCP connection": "MCP 연결",
  "Agent Skills kept by this Manager, for its projects and sessions.":
    "이 Manager가 보관하는 에이전트 스킬입니다. 이 Manager의 프로젝트와 세션에서 씁니다.",
  "MCP servers registered at this Manager, for its projects.":
    "이 Manager에 등록된 MCP 서버입니다. 이 Manager의 프로젝트에서 씁니다.",
  "In a project": "프로젝트별",
  "In this project": "이 프로젝트에서",
  "{name} in this project": "이 프로젝트의 {name}",
  "Default (on)": "기본값 (켜짐)",
  "Default (off)": "기본값 (꺼짐)",
  On: "켜기",
  Off: "끄기",
  "Files of {name}": "{name}의 파일",
  "This skill was changed since you opened it. Copy what you need, then open it again.":
    "이 스킬을 연 뒤에 내용이 바뀌었습니다. 필요한 부분을 복사해 두고 다시 여세요.",
  "This skill is kept at the hub. Change it there.":
    "허브에 보관된 스킬입니다. 허브에서 바꾸세요.",
  "Sessions see a change from their next agent start.":
    "세션에는 다음 에이전트 시작부터 반영됩니다.",
  "Sessions see a change from their next agent start. A running agent is never restarted.":
    "세션에는 다음 에이전트 시작부터 반영됩니다. 실행 중인 에이전트를 다시 시작하지는 않습니다.",
  "Discard changes": "변경 내용 버리기",
  Library: "라이브러리",
  "This machine is a node of the hub. Skills kept at the hub are switched, changed and removed there.":
    "이 컴퓨터는 허브의 노드입니다. 허브에 보관된 스킬은 허브에서 켜고 끄고, 바꾸고, 제거합니다.",
  "View files": "파일 보기",
  "Edit files": "파일 편집",
  "A project follows the default until it decides for itself. A session may still decide otherwise, with cxz skill enable --session.":
    "프로젝트가 따로 정하지 않으면 기본값을 따릅니다. 세션은 cxz skill enable --session으로 다르게 정할 수 있습니다.",
  "{name} is in the library already. This replaces it whole.":
    "{name} 스킬이 라이브러리에 이미 있습니다. 통째로 바뀝니다.",
  "Its name and description then reach every session here, unless a project or session decides otherwise.":
    "프로젝트나 세션이 다르게 정하지 않으면, 이름과 설명이 이곳의 모든 세션에 전달됩니다.",
  "Remove {name}? Its files and what projects and sessions decided about it are deleted, which cannot be undone.":
    "{name} 스킬을 제거할까요? 파일과 함께 프로젝트와 세션이 정한 설정도 삭제되며, 되돌릴 수 없습니다.",
  "kept at the hub": "허브에 보관됨",
  "brought by a hub": "허브에서 가져옴",
  "left out for Claude: {keys}": "Claude에 전달하지 않음: {keys}",
  "From the repository": "저장소에서 가져오는 것",
  "Claude is given the CLAUDE.md, skills, commands and agents a project's repository has, but never its settings, hooks or MCP servers. Codex reads its own files there by itself.":
    "프로젝트 저장소의 CLAUDE.md, 스킬, 명령, 에이전트를 Claude에 전달합니다. 저장소의 설정, 훅, MCP 서버는 전달하지 않습니다. Codex는 저장소의 자기 파일을 직접 읽습니다.",
  "Given to Claude": "Claude에 전달",
  "Every project": "모든 프로젝트",
  "Unless it decides for itself.": "프로젝트가 따로 정하지 않은 경우입니다.",
  "Repository instructions on by default": "저장소 지침을 기본으로 켜기",
  "Repository instructions in this project": "이 프로젝트의 저장소 지침",
  Instructions: "지침",
  "a skill in the library has the name": "라이브러리의 스킬이 같은 이름을 씀",
  "a mapped file has the name": "매핑된 파일이 같은 이름을 씀",
  "another one in the repository has the name":
    "저장소의 다른 항목이 같은 이름을 씀",
  "it leads outside the workspace": "작업 공간 밖으로 연결됨",
  "over the size or number limit": "크기나 개수 제한을 넘음",
  "only its beginning, being too long": "너무 길어 앞부분만 전달",
  "its name cannot be used": "쓸 수 없는 이름",
  "without some of its files": "일부 파일 제외",
  "it cannot be read": "읽을 수 없음",
  Yes: "예",
  No: "아니요",
  Shadowed: "가려짐",
  "This project's repository has nothing for Claude.":
    "이 프로젝트의 저장소에는 Claude에 전달할 것이 없습니다.",
  "The repository can be listed while the project runs, with a runtime that is up to date.":
    "프로젝트가 실행 중이고 런타임이 최신일 때 저장소의 내용을 볼 수 있습니다.",
  "changed here, decide at the hub": "여기서 바뀜, 허브에서 결정하세요",
  "differs from the hub's": "허브의 내용과 다름",
  "The ID takes up to 64 letters, digits, hyphens and underscores, and begins with a letter or a digit.":
    "ID는 영문자, 숫자, 하이픈, 밑줄로 64자까지 쓸 수 있고, 영문자나 숫자로 시작해야 합니다.",
  "{id} is registered already.": "{id}은(는) 이미 등록되어 있습니다.",
  "A value has no name.": "이름이 없는 값이 있습니다.",
  "{name} is there twice.": "{name}이(가) 두 번 있습니다.",
  "built in": "내장",
  Disconnected: "연결 끊김",
  "Not connected": "연결되지 않음",
  "Held by the agent": "에이전트가 관리",
  "Add MCP server": "MCP 서버 추가",
  "Edit MCP server": "MCP 서버 편집",
  "Remove MCP server": "MCP 서버 제거",
  "Command (stdio)": "명령 (stdio)",
  "URL (HTTP)": "URL (HTTP)",
  Command: "명령",
  "Arguments, one in each line": "인자, 한 줄에 하나씩",
  Headers: "헤더",
  "Add header": "헤더 추가",
  "Add variable": "변수 추가",
  "Values are stored at the Manager and not shown again. Keep credentials out of names, arguments and URLs, which are.":
    "값은 Manager에 저장되며 다시 표시되지 않습니다. 이름, 인자, URL은 표시되므로 인증 정보를 넣지 마세요.",
  "Agents send their requests and these headers to this URL. Its tools are as trustworthy as whoever runs it.":
    "에이전트가 요청과 이 헤더를 이 URL로 보냅니다. 운영하는 쪽을 신뢰할 수 있을 때만 추가하세요.",
  "This command runs in the container of every project that has the server on, with its files and network access. Add only what you would run there yourself.":
    "이 명령은 서버를 켠 모든 프로젝트의 컨테이너에서 실행되며, 그곳의 파일과 네트워크에 접근할 수 있습니다. 직접 실행해도 될 만한 것만 추가하세요.",
  "Every project here then has it, unless one decides otherwise.":
    "프로젝트가 다르게 정하지 않으면, 이곳의 모든 프로젝트에서 켜집니다.",
  Add: "추가",
  Value: "값",
  "Value of {name}": "{name}의 값",
  "Stored. Leave empty to keep.": "저장됨. 비워 두면 유지됩니다.",
  "Remove {name}": "{name} 제거",
  "Log of {name}": "{name} 로그",
  Log: "로그",
  "It wrote nothing.": "출력한 내용이 없습니다.",
  "What it wrote to stderr for {session}, up to 1 MiB since it last connected. Values of its environment are masked.":
    "{session} 세션에서 마지막으로 연결된 뒤 stderr에 출력한 내용입니다(최대 1 MiB). 환경 변수의 값은 가려집니다.",
  "In its sessions": "프로젝트의 세션",
  "What the project's running agents started with. Saved changes wait for their next start.":
    "프로젝트의 실행 중인 에이전트가 시작할 때 받은 설정입니다. 저장한 변경은 다음 시작부터 반영됩니다.",
  "No agent is running.": "실행 중인 에이전트가 없습니다.",
  "It started without MCP servers.": "MCP 서버 없이 시작했습니다.",
  "MCP servers of {name}": "{name}의 MCP 서버",
  "View log": "로그 보기",
  "adds {names}": "{names} 추가",
  "drops {names}": "{names} 제외",
  "The next agent start {changes}.": "다음 에이전트 시작에 반영: {changes}.",
  "The next agent start takes a changed definition.":
    "다음 에이전트 시작에 바뀐 정의가 반영됩니다.",
  "This Manager does not offer its MCP servers. Update cxz there.":
    "이 Manager는 MCP 서버 관리를 제공하지 않습니다. 그곳의 cxz를 업데이트하세요.",
  Servers: "서버",
  "Add server": "서버 추가",
  "No MCP servers yet.": "아직 MCP 서버가 없습니다.",
  "This Manager would drop the stored values of a server that is edited. Update cxz there to edit one here.":
    "이 Manager에서 서버를 편집하면 저장된 값이 사라집니다. 여기서 편집하려면 그곳의 cxz를 업데이트하세요.",
  "A project follows the default until it decides for itself. All of its sessions and agents have the same servers.":
    "프로젝트가 따로 정하지 않으면 기본값을 따릅니다. 프로젝트의 모든 세션과 에이전트에 같은 서버가 적용됩니다.",
  "Remove {name}? Its definition, its stored values and what projects decided about it are deleted, which cannot be undone. Running agents keep it until they restart.":
    "{name} 서버를 제거할까요? 정의와 저장된 값, 프로젝트가 정한 설정이 삭제되며, 되돌릴 수 없습니다. 실행 중인 에이전트는 다시 시작할 때까지 계속 사용합니다.",
  Starting: "시작 중",
  "The project is being started, which can take minutes.":
    "프로젝트를 시작하고 있습니다. 몇 분 걸릴 수 있습니다.",
  "The connection was lost while the project was starting. It may still be; its state is shown here once the connection is back.":
    "프로젝트를 시작하는 중에 연결이 끊겼습니다. 아직 시작 중일 수 있으며, 다시 연결되면 여기에 상태가 표시됩니다.",
  "{name} is gone": "{name} 노드가 없습니다",
  "The hub does not list this node for you any more. It was removed, and has to be added and joined again to come back. Nothing on the machine is deleted.":
    "허브의 내 노드 목록에 이 노드가 더 이상 없습니다. 제거된 것이며, 다시 쓰려면 새로 추가하고 연결해야 합니다. 머신에서 삭제된 것은 없습니다.",
  "Your session has ended. Sign in to go on where you were. Message drafts in this tab are kept.":
    "세션이 끝났습니다. 로그인하면 보던 곳에서 이어집니다. 이 탭에 작성하던 메시지는 유지됩니다.",
  "If the hub refuses you, its administrator no longer admits this account.":
    "허브가 로그인을 거부하면 관리자가 이 계정을 더 이상 허용하지 않는 것입니다.",
  "If this hub's certificate comes from a private CA, the machine does not know it. Put this before the hub's address in the first command:":
    "이 허브의 인증서를 사설 CA가 발급했다면 머신은 그 인증서를 신뢰하지 않습니다. 첫 명령의 허브 주소 앞에 다음을 넣으세요:",
  "If this hub's certificate comes from a private CA, that machine does not know it. Put this before the hub's address:":
    "이 허브의 인증서를 사설 CA가 발급했다면 그 머신은 인증서를 신뢰하지 않습니다. 허브 주소 앞에 다음을 넣으세요:",
  "Not pasted: the terminal takes at most 1 MiB at once. Use a file instead.":
    "붙여넣지 않았습니다. 터미널은 한 번에 1 MiB까지만 받습니다. 대신 파일을 사용하세요.",
  "The shell is not reading and too much input was waiting (1 MiB at most), so the terminal was closed. Reconnect to start another.":
    "셸이 입력을 읽지 않는데 대기 중인 입력이 너무 많아(최대 1 MiB) 터미널을 닫았습니다. 다시 연결하면 새로 시작합니다.",
  "Session records": "세션 기록",
  "What sessions of this Manager record, for all of its projects.":
    "이 Manager의 세션이 기록하는 내용입니다. 모든 프로젝트에 적용됩니다.",
  "Kept per session": "세션별 보관량",
  "One kind over its limit takes nothing from another. What a restart needs is always kept, and the provider's own files are not affected.":
    "한 종류가 한도를 넘어도 다른 종류의 기록은 줄지 않습니다. 재시작에 필요한 내용은 항상 보관하며, 제공자의 자체 파일에는 영향이 없습니다.",
  "Removal is off on this Manager, so no limit applies until it is on.":
    "이 Manager에서는 기록 제거가 꺼져 있어, 켤 때까지 한도가 적용되지 않습니다.",
  Record: "기록",
  Limit: "한도",
  "Limit of {name}": "{name} 한도",
  "Change what is recorded?": "기록 설정을 변경할까요?",
  "Records over this limit are permanently removed from every session, the oldest first.":
    "이 한도를 넘는 기록은 모든 세션에서 오래된 것부터 영구히 제거됩니다.",
  "Nothing that is recorded now is removed by this.":
    "이 변경으로 지금 있는 기록이 제거되지는 않습니다.",
  "Saved. Running sessions apply it at their next check.":
    "저장했습니다. 실행 중인 세션은 다음 확인 때 적용합니다.",
  "Whole turns are removed, the oldest first.":
    "오래된 턴부터 턴 단위로 제거합니다.",
  "Tool input and output": "도구 입력과 출력",
  "Old contents are removed. That it was done, and on what, stays.":
    "오래된 내용을 제거합니다. 무엇을 대상으로 실행했는지는 남습니다.",
  "File changes": "파일 변경",
  "Old contents are removed. Which files changed stays.":
    "오래된 내용을 제거합니다. 어떤 파일이 바뀌었는지는 남습니다.",
  "Work done": "수행한 작업",
  "The oldest tool runs are removed.": "가장 오래된 도구 실행부터 제거합니다.",
  "Usage per turn": "턴별 사용량",
  "The oldest usage reports are removed.":
    "가장 오래된 사용량 보고부터 제거합니다.",
  "Provider stream, verbatim": "제공자 스트림 원문",
  "The oldest lines are removed. The conversation made from them stays.":
    "가장 오래된 줄부터 제거합니다. 이를 바탕으로 만든 대화는 남습니다.",
  "Provider replies, verbatim": "제공자 응답 원문",
  "Applies to what is recorded from now on.":
    "앞으로 기록하는 내용부터 적용됩니다.",
  "The oldest are removed.": "가장 오래된 것부터 제거합니다.",
  "{size} MiB": "{size} MiB",
  Unlimited: "무제한",
  "Not recorded": "기록 안 함",
  Recorded: "기록함",
  "{name}: not applied. {message}": "{name}: 적용하지 못했습니다. {message}",
  "Stopped projects that take it when they start: {count}":
    "시작할 때 적용할 중지된 프로젝트: {count}",
  "Kept at {version}": "{version}에 고정됨",
  "Updates by itself": "스스로 업데이트",
  "From this hub": "이 허브에서 시작",
  "By hand on its host": "호스트에서 직접",
  "Managed by its deployment": "배포(Deployment)가 관리함",
  "It does not take updates from the hub":
    "허브에서 시작한 업데이트를 받지 않습니다",
  "It takes updates from another hub": "다른 허브에서 업데이트를 받습니다",
  "It is kept at one version on its host": "호스트에서 한 버전에 고정했습니다",
  "It was made never to update": "업데이트하지 않도록 설치했습니다",
  "It runs a build of its own": "자체 빌드를 실행하고 있습니다",
  "An update is under way or waiting already":
    "이미 업데이트 중이거나 대기 중입니다",
  "It is up to date": "최신 버전입니다",
  "That version is not newer than what it runs":
    "지금 실행 중인 버전보다 새 버전이 아닙니다",
  "Its release source has no such version":
    "릴리스 소스에 그런 버전이 없습니다",
  "That version is not of the channel it follows":
    "따르는 채널의 버전이 아닙니다",
  "Too many requests; try again later":
    "요청이 너무 많습니다. 잠시 후 다시 시도하세요",
  "This node is suspended": "이 노드는 정지되었습니다",
  "Whoever asked for it may not do so anymore":
    "요청한 사람에게 더 이상 권한이 없습니다",
  "Another installation has joined as this node since":
    "그 뒤에 다른 설치가 이 노드로 참가했습니다",
  "The sequence was stopped by one that failed":
    "실패한 노드가 있어 순서를 멈췄습니다",
  "It put the previous version back": "이전 버전으로 되돌렸습니다",
  "It does not take updates from the hub anymore":
    "더 이상 허브에서 시작한 업데이트를 받지 않습니다",
  "It was updated on its host meanwhile": "그 사이 호스트에서 업데이트했습니다",
  "It has not said what became of it": "결과를 알려 오지 않았습니다",
  "It had begun already and goes on": "이미 시작되어 계속 진행합니다",
  "being cancelled": "취소하는 중",
  "waiting for its turn": "차례를 기다리는 중",
  "waiting for 1 turn": "턴 1개를 기다리는 중",
  "waiting for {count} turns": "턴 {count}개를 기다리는 중",
  "waiting until it is idle": "유휴 상태가 되기를 기다리는 중",
  "being updated": "업데이트 중",
  updated: "업데이트함",
  failed: "실패",
  refused: "거부됨",
  skipped: "건너뜀",
  cancelled: "취소됨",
  "Updates of nodes": "노드 업데이트",
  "A node takes an update from here only if its host agreed to that. It gets the release itself, and waits for running turns.":
    "노드는 호스트에서 동의한 경우에만 여기서 시작한 업데이트를 받습니다. 릴리스는 노드가 직접 내려받고, 실행 중인 턴이 끝나기를 기다립니다.",
  "Stop the sequence": "순서 멈추기",
  "Update all of mine": "내 노드 모두 업데이트",
  "Update everyone's": "모든 사람의 노드 업데이트",
  "Left out:": "제외됨:",
  "Last update": "마지막 업데이트",
  "Update {name}": "{name} 업데이트",
  "Update everyone's nodes": "모든 사람의 노드 업데이트",
  "Update all your nodes": "내 노드 모두 업데이트",
  Update: "업데이트",
  "It is asked for the newest version of the channel it follows. Its Manager restarts once its running turns are over.":
    "따르는 채널의 최신 버전으로 업데이트하도록 요청합니다. 실행 중인 턴이 끝나면 Manager가 다시 시작됩니다.",
  "It is not attached. It is asked when it comes back within a day.":
    "연결되어 있지 않습니다. 하루 안에 다시 연결되면 요청합니다.",
  "One node at a time, and none after one that fails. Nodes that are not attached are asked when they come back within a day.":
    "한 번에 한 노드씩 업데이트하고, 하나라도 실패하면 나머지는 하지 않습니다. 연결되지 않은 노드는 하루 안에 다시 연결되면 요청합니다.",
  "Cancel the update": "업데이트 취소",
  "not known yet": "아직 알 수 없음",
  "As of when it was last attached.": "마지막으로 연결되었을 때 기준입니다.",
  "{version} is available": "{version} 사용 가능",
  "1 project runs another build": "프로젝트 1개가 다른 빌드를 실행 중",
  "{count} projects run another build":
    "프로젝트 {count}개가 다른 빌드를 실행 중",
  Until: "기한:",
  "Update controls for {name}": "{name} 업데이트 제어",
  "Shows who starts updates; add self, hub or manual to set it.":
    "업데이트를 누가 시작하는지 보여 줍니다. self, hub, manual을 붙이면 바꿉니다.",
  "Updates are started from the hub now.":
    "이제 허브에서 업데이트를 시작합니다.",
  "Updates are started on the host only now.":
    "이제 호스트에서만 업데이트를 시작합니다.",
  "Updates are started": "업데이트 시작",
  "from the hub {hub}": "허브 {hub}에서",
  "by itself": "스스로",
  "by hand on the host": "호스트에서 직접",
  "Let the hub start updates": "허브가 업데이트를 시작하도록 허용",
  "Take no updates from the hub": "허브의 업데이트 받지 않기",
  "Whoever owns this node on {hub}, and that hub's administrators, may then have it updated to a newer version of its channel. It does not update by itself anymore.":
    "{hub}에서 이 노드를 소유한 사람과 그 허브의 관리자가 채널의 더 새로운 버전으로 업데이트할 수 있게 됩니다. 더 이상 스스로 업데이트하지 않습니다.",
  "This is not changed through a hub. Open this installation at its own address, or use its host.":
    "허브를 통해서는 바꿀 수 없습니다. 이 설치의 주소를 직접 열거나 호스트에서 바꾸세요.",
} satisfies LanguagePack;
