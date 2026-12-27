# Warigari

[English](../README.md) · [한국어](ko.md) · [简体中文](zh-Hans.md) · [हिन्दी](hi.md) · [Español](es.md) · [Français](fr.md) · [설치](install.md) · [UI 가이드](ui-guide.md) · [CLI 계약](contracts/cli.md) · [기기 마이그레이션](device-migration.md) · [자동화](automation-guide.md) · [기여](../CONTRIBUTING.md)

Warigari는 개발자의 프로젝트 폴더 구조를 여러 기기에서 그대로 유지할 수 있게 관리하는 도구입니다. 로컬 프로젝트 폴더를 스캔해 Git 저장소를 덮어쓰기 없이 안전하게 정리하고, 비공개 GitHub 저장소나 오프라인 아카이브로 카탈로그를 동기화한 뒤 검토된 계획을 통해 다른 기기에 복원합니다.

현재 버전: `v1.38.0` (MIT). 지원 대상: Linux, macOS, Windows (x64, ARM64).

## 주요 기능

- **워크스페이스 및 탐색** — 기기별 기본값을 포함한 다중 워크스페이스를 지원합니다. 폴더 스캔은 각 Git 저장소 경계에서 멈추고 `.warigariignore`를 따르며, GitHub(포크 포함) 및 GitLab.com 체크아웃을 등록할 수 있습니다.
- **안전한 로컬 정리** — 카테고리·저장소 이동, 파일 유지 삭제, 복구 가능한 격리(quarantine), 배치 충돌 해결, 재개·취소를 지원하는 작업 이력을 제공합니다. 기존 폴더는 절대 덮어쓰지 않습니다.
- **Git 작업** — 선택 및 일괄 `status`, `clone`, `fetch`, fast-forward 전용 `pull`, 일반 `push`와 최초 공개 검토(ignore 규칙, 파일 선택, 저장소 메타데이터)를 지원합니다. force-push, 자동 stash, 자동 merge, 자동 rebase는 하지 않습니다.
- **카탈로그 동기화 및 기기 전환** — 비공개 GitHub 카탈로그 기반 수동 업로드·다운로드, 자동 다운로드, 선택형 자동 업로드, 항목별 충돌 검토, 작업 세션, 정확한 커밋에 고정된 공유 복원 프로필을 제공합니다.
- **기기 설정 및 오프라인 전송** — 재개 가능한 기기 설정(128개 단위 그룹, 최대 2,048개 프로젝트), 워크스페이스 상태·저장소 위치 비교, 실패 프로젝트 선택 재시도를 포함한 업데이트 검사, 마이그레이션 리허설, `.repos` 가져오기/내보내기, 워크스페이스 번들, 전체·증분 오프라인 Git 전송 ZIP을 지원합니다.
- **환경 관리 및 자격 증명 금고** — 런타임 검사(`node`, `python`, `bun`, `go`), 격리된 `mise` 설치, `.warigari-environment.json` 활성화(`environment shell`/`exec`), OS 자격 증명 저장소 기반 암호화 금고를 제공합니다.
- **CLI, 로컬 UI 및 자동화** — 동일한 `wrgr` 및 `warigari` 명령어, 번들형 Svelte 웹 UI(`wrgr ui`, `en`·`ko`·`zh-Hans`·`hi`·`es`·`fr` 지원), 스키마 기반 엄격한 JSON 요청 실행, 전역 npm·pnpm·Bun 및 직접 설치 아카이브 업그레이드를 지원합니다.

커밋되지 않은 파일의 기기 간 전송은 지원 범위에 포함되지 않습니다.

## 설치 및 업데이트

GitHub Releases의 직접 실행 아카이브를 사용하거나 소스에서 직접 빌드합니다. 전역 npm·pnpm·Bun 패키지는 Node.js 런처(Node.js `>=24`)와 OS/CPU별 선택적 패키지를 사용하며, 직접 배포되는 ZIP 실행 파일은 UI가 내장되어 Node.js나 Go가 필요하지 않습니다. Git과 `gh`는 Git·GitHub 작업에만 필요하며 `version`, `help`, 로컬 UI 실행에는 필요하지 않습니다.

```sh
wrgr upgrade --check
wrgr upgrade --yes   # 실행 중인 UI를 먼저 종료
```

패키지 관리자 설치, 직접 실행 파일 구성, SHA-256 검증, ZIP 자동 업데이트, Windows 로그인 자동 실행 설정은 [install.md](install.md)를 참고하세요.

## 소스에서 빌드 및 실행

개발 요구 사항: Go `1.27.5`(`go.mod` 모듈 기준 `go 1.27.0`), Node.js `>=24`, Bun `1.4.5`.

```sh
bun install --frozen-lockfile
bun run build
bun run cli version --json
bun run cli ui
```

체크아웃에서 실행하는 명령은 전역 설치를 변경하지 않습니다. 헤드리스 환경에서는 `bun run cli ui --no-open`을 실행하고 터미널에 출력된 비공개 실행 파일 경로를 여세요(해당 파일은 공유하지 마세요). 포그라운드 서버는 `Ctrl+C`로 종료합니다.

## 사용법

아래 예시는 `bun run cli`를 사용합니다. 설치된 환경에서는 동일한 `wrgr` 또는 `warigari` 명령을 사용하면 됩니다. `plan_<uuid>`, `ws_<uuid>`, `repo_<uuid>` 등은 이전 명령에서 반환된 실제 ID로 바꾸세요.

### 워크스페이스 구성

워크스페이스 생성은 설정만 저장하며 스캔이나 파일 이동을 수행하지 않습니다. 처음 만든 워크스페이스가 이 기기의 기본값이 됩니다. 절대 경로 `WARIGARI_DATA_DIR`을 지정하면 메타데이터를 분리할 수 있습니다.

```sh
bun run cli workspace list --json
bun run cli workspace create --name Default --root /absolute/existing/projects --plan --json
bun run cli plan show plan_<uuid> --json
bun run cli plan apply plan_<uuid> --json --non-interactive
```

`--plan` 대신 `--yes`로 바로 생성하거나, `workspace select --workspace ws_<uuid> --yes`로 기본 워크스페이스를 변경할 수 있습니다. `workspace set-root --workspace ws_<uuid> --root /absolute/existing/other --plan`은 실제 폴더를 옮기지 않고 메타데이터 루트 변경 계획만 미리 봅니다. Windows에서는 `C:\Projects` 같은 네이티브 절대 경로를 받습니다. 메타데이터 백업 상태는 `storage status`와 `storage backups`로 확인합니다.

### 프로젝트 탐색 및 정리

```sh
bun run cli scan --workspace ws_<uuid> --json
bun run cli scan register --workspace ws_<uuid> --scan scan_<uuid> \
  --candidate candidate_<sha256hex> --plan --json
bun run cli plan apply plan_<uuid> --json

bun run cli category list --workspace ws_<uuid> --json
bun run cli category add --workspace ws_<uuid> --name Personal --plan --json
bun run cli repo move repo_<uuid> --workspace ws_<uuid> --category cat_<uuid> --plan --json
bun run cli plan apply plan_<uuid> --json

bun run cli operation list --json
bun run cli operation show op_<uuid> --json
bun run cli operation resume op_<uuid> --json
```

`--candidate`를 반복하면 여러 프로젝트를 한 번에 선택할 수 있으며 상위 카테고리는 자동 포함됩니다. 대상 경로가 막혀 있으면 대안을 제시하고 기존 폴더를 덮어쓰지 않습니다. 카탈로그 삭제 시 파일 유지 또는 복구 가능한 격리를 선택할 수 있으며, 로컬 체크아웃 삭제는 카탈로그 항목을 남긴 채 격리 또는 별도 확인된 영구 삭제를 제공합니다.

### Git 작업

```sh
bun run cli repo status --workspace ws_<uuid> --json
bun run cli repo fetch --workspace ws_<uuid> --repo repo_<uuid> --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli auth status --json
```

`pull`과 `push`도 동일한 검토·적용 흐름을 따릅니다. `pull`은 작업 트리가 깨끗할 때 fast-forward만 수행합니다. 최근 fetch가 없는 수치는 오래된 상태(stale)로 표시되며 확인할 수 없는 값은 0이 아닌 미상(unknown)으로 반환됩니다. 새 저장소 복제는 `repo clone --github owner/repository --category root --plan`으로 검토 후 적용합니다.

### 기기 간 동기화 및 복원

```sh
# 첫 번째 기기에서 비공개 카탈로그 연결 및 업로드
bun run cli sync connect --repository owner/private-catalog --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli sync upload --plan --json
bun run cli plan apply plan_<uuid> --json

# 다른 기기에서 다운로드 후 로컬 루트 연결 및 복원
bun run cli sync download --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli sync status --json
bun run cli workspace attach --workspace ws_<uuid> --root /absolute/existing/projects --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli category place cat_<uuid> --workspace ws_<uuid> --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli repo clone --workspace ws_<uuid> --repo repo_<uuid> --plan --json
```

연결 전에 사용할 GitHub 계정을 명시적으로 선택하세요. 새 기기에서는 별도 워크스페이스를 만들기 전에 먼저 다운로드한 뒤 공유 워크스페이스 ID를 로컬 루트에 연결하고 상위 카테고리부터 배치합니다. 카탈로그 수락만으로 로컬 폴더가 이동·삭제되거나 선택하지 않은 저장소가 복제되지는 않습니다. 원격에서 삭제된 항목은 로컬 고아 바인딩으로 남아 파일 유지 또는 격리를 직접 결정할 수 있습니다. 자동 동기화 상태는 `sync automatic-status --json`, 목표 구조와 실제 배치 비교는 `workspace reconcile`, 저장·고정된 복원 검토는 `workspace restore-review`와 `workspace restore-overview`로 확인합니다.

### 기기 설정, 업데이트, 상태 검사 및 오프라인 전송

```sh
wrgr setup inspect --json                                      # 로컬 준비 상태 및 체크포인트
wrgr workspace update -w ws_<uuid> --check --json              # 앱·카탈로그·추적 브랜치 확인
wrgr workspace health --workspace ws_<uuid> --locations --json # 등록 경로와 로컬 체크아웃 비교
wrgr transfer export --workspace ws_<uuid> --repo repo_<uuid> --output dev.warigari --json
wrgr environment inspect --workspace ws_<uuid> --repo repo_<uuid> --json
```

로컬 UI의 **Overview**, **Set up this computer**, **Projects → More actions → Preview project environment**에서도 같은 작업을 진행할 수 있습니다.

- [기기 설정](contracts/cli.md#device-setup) — 최대 2,048개 프로젝트를 128개 단위 체크포인트 그룹으로 계획하며 재연결 전용 모드와 공유 프로필 번들을 지원합니다.
- [워크스페이스 업데이트](contracts/cli.md#workspace-update) — 추적 브랜치 fetch, 깨끗한 fast-forward 검토, 최근 리포트 확인, 실패 프로젝트 선택 재시도를 제공합니다.
- [워크스페이스 상태](contracts/cli.md#workspace-health) — 기록된 상태 요약, 수동 검사, 로컬 체크아웃 간 저장소 위치 비교를 제공합니다.
- [오프라인 전송](contracts/cli.md#offline-transfer) — Git 호스트 연결 없이 이동식 저장매체로 전체·증분 Git 번들을 내보내기·검사·가져오기·복원·비교합니다.
- [프로젝트 활성화](contracts/cli.md#project-activation) — 런타임 요구 사항 검사, 격리된 `mise` 툴체인 설치, `environment shell`/`exec` 실행을 지원합니다.
- [기기 마이그레이션 가이드](device-migration.md) 및 [UI 가이드](ui-guide.md) — 비공개 HTTPS 체크아웃, 기기 전환, 작업 세션, 마이그레이션 리허설, 선택 복구를 다룹니다.

### JSON 자동화

```sh
bun run cli schema --json --non-interactive
bun run cli request --file request.json --json --non-interactive
bun run test:automation
```

지원되는 명령, 스키마, 확인 정책은 `schema`로 조회합니다. 직접 변경은 명시적 확인이 필요하며 저장된 계획, 삭제 정책, 충돌 선택, 리비전 가드는 그대로 강제됩니다. 자세한 내용은 [automation-guide.md](automation-guide.md)와 [automation-client.mjs](../examples/automation-client.mjs)를 참고하세요.

## 검증

```sh
bun run check
bun run test
bunx playwright install chromium
bun run test:e2e
```

`bun run verify`는 빌드·검사·테스트·브라우저 테스트를 순서대로 실행하고 로그를 `dist/verify-*.log`에 기록합니다. 로컬 배포 패키지 스모크 테스트 명령은 다음과 같습니다.

```sh
bun run build:all
bun run pack:local
bun run test:packages
```

자동화 검사는 임시 디렉터리와 로컬 Git 전송만 사용하며 GitHub나 사용자의 실제 프로젝트 폴더에 접근하지 않습니다.

## 문서 목록

| 문서 | 내용 |
| --- | --- |
| [요구 사항](requirements.md) | 범위 및 인수 시나리오 |
| [아키텍처](architecture.md) | Go 코어, Svelte UI, 로컬 HTTP, 패키징 |
| [개발 계획](development-plan.md) | 단계별 목표, 의존성, 완료 기준 |
| [운영 정책](policies.md) | 인증, 탐색, 경로, Git, 삭제, 동기화 규칙 |
| [자격 증명 금고](credential-vault.md) | 기기 간 암호화 자격 증명 관리 |
| [데이터 계약](contracts/data.md) | 공유 카탈로그 및 기기 로컬 상태 스키마 |
| [작업 계약](contracts/operations.md) | 계획, 충돌, 사전 조건, 복구 |
| [CLI 계약](contracts/cli.md) | 명령어, 플래그, JSON 형식, 오류, 종료 코드 |
| [HTTP 계약](contracts/http-api.md) | 로컬 UI 전송 및 세션 경계 |
| [자동화 가이드](automation-guide.md) | 스키마, 종료 코드, 재실행, 클라이언트 안내 |
| [설치 및 업데이트](install.md) | 패키지 및 직접 실행 파일 워크플로 |
| [UI 가이드](ui-guide.md) | 워크벤치에서의 설정, 복원, Git 작업, 복구 |
| [기기 마이그레이션](device-migration.md) | 비공개 체크아웃, 오프라인 번들, 복구 흐름 |

단계별 과거 기록은 `docs/phase-1.md`~`docs/phase-10.md`에 보관되어 있습니다.

## 기여

변경 전에 [CONTRIBUTING.md](../CONTRIBUTING.md)를 확인하세요. 기본 프로젝트 문서, 코드 주석, 공개 인터페이스는 영어를 기준으로 작성합니다.

## 라이선스

[MIT](../LICENSE), copyright 2026 Warigari contributors.
