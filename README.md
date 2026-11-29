# ACTFEX

**ACTFEX** (Autonomous Capture the Flag Expert)는 CTF(Capture the Flag) 문제 풀이 과정을 기록하고 분석하기 위한 프로젝트입니다. Go 백엔드, Next.js 웹 화면, PostgreSQL 저장소를 사용합니다.

> **현재 상태:** 기존 작업·세션·그래프 기반 위에 ChatGPT 계정 연결과 모델 프로필 지원이 추가되었습니다. 아래의 CTF 전용 데이터 모델과 화면은 아직 개발 목표입니다. 현재 기능과 계획을 구분해 읽어 주세요.

## 목표

- Web, Forensics, Reversing, Pwn, Crypto 등 분야에 공통으로 적용되는 **문제 → 자료 → 가설 → 시도 → 관찰 → 다음 시도 → 플래그** 흐름을 만든다.
- 시도와 결과를 영속적으로 기록해, LLM(Large Language Model)의 대화 맥락이 압축되거나 세션이 바뀌어도 실패한 시도와 플래그 후보를 되풀이하지 않게 한다.
- 탐색 그래프는 원인과 증거의 **분기 관계**로 표현하고, 시간순 실행 기록은 별도 로그로 제공한다.
- 문제 파일과 추출물 중심의 자산 그래프를 만들고 탐색 그래프의 사실·시도와 방향성 있는 관계로 연결한다.
- 로컬 문제 파일 접근, 분야별 분석 도구, 플래그 후보 검증을 CTF 작업 흐름에 맞게 제공한다.

## 현재 구현된 기반

Go 백엔드, Next.js 웹 화면, PostgreSQL 저장소, 작업·세션 기록, 탐색 그래프와 자산 그래프가 있습니다. ChatGPT 계정 연결은 로컬에 암호화해 저장되며, 만료된 액세스 토큰을 갱신할 수 있습니다. 그래프와 자산 모델은 아직 CTF 문제 중심으로 정리하는 중입니다.

| 살펴볼 곳 | 현재 역할 |
| --- | --- |
| `agent/planner.go`, `agent/worker.go` | 탐색 방향 생성과 실행 |
| `agent/tools.go`, `agent/toolcatalog.go` | 에이전트 도구 연결 |
| `db/` | 작업, 그래프, 자산, 실행 기록 저장 |
| `web/src/app/(main)/function/tasks/detail/_tabs/graph-tab.tsx` | 기존 탐색 그래프 화면 |
| `web/src/app/(main)/function/tasks/detail/_tabs/assets-tab.tsx` | 기존 작업 자산 화면 |
| `skills/` | 에이전트에 제공되는 스킬 |

## 개발 순서

1. 기존 작업·그래프·도구 흐름을 CTF 문제 1개 기준으로 추적하고, 유지할 부분과 바꿀 부분을 확정한다.
2. 문제 유형, 첨부 파일, 파생 파일, 가설, 시도, 관찰, 플래그 후보 및 검증 결과의 저장 모델을 정의한다.
3. Planner/Worker가 새 모델을 읽고 기록하도록 바꾼 뒤, 동일 시도와 기각된 플래그의 재제출을 막는다.
4. 시간순 로그와 분기형 탐색 그래프를 분리하고, 파일·추출물 자산 그래프와 증거 관계를 시각화한다.
5. 분야별 도구·스킬을 추가하고 실제 CTF 문제로 풀이 시간과 재시도 횟수를 평가한다.

## 로컬 실행 참고

ACTFEX는 Docker Compose 기반으로 실행합니다. 현재 빌드와 환경 변수의 상세 내용은 [기반 프로젝트의 설치 안내](ARTEX-UPSTREAM.md#installation)를 참고하세요. `.env`, `keys/`, 데이터 파일은 로컬에서 관리하며 Git에서 제외합니다.

### ChatGPT 계정 연결 확인

로컬 ACTFEX의 `http://127.0.0.1:8787`을 연 뒤 **LLM → ChatGPT → Check ChatGPT connection**을 선택합니다. **Continue with ChatGPT**를 누르고 새 탭에서 플랜 사용에 동의하면, 설정 화면에 모델 응답 확인 결과가 표시됩니다.

로그인한 계정에서 표시 가능한 모델을 직접 선택하고 **Test selected model**을 누르면 짧은 텍스트 요청을 보냅니다. 연결은 로컬 키 디렉터리에 암호화해 저장하며, 서버를 재시작해도 복원됩니다. 화면을 열거나 모델을 확인할 때 액세스 토큰이 만료됐다면 자동으로 갱신합니다. 화면에는 액세스 토큰 만료 시각과 리프레시 토큰의 예상 만료 시각(KST), 남은 날짜와 시간이 표시됩니다.

## 출처와 라이선스

ACTFEX는 [BaaRai/ARTEX](https://github.com/BaaRai/ARTEX)를 기반으로 합니다. 원본의 상세 설명과 기여 기록은 [ARTEX-UPSTREAM.md](ARTEX-UPSTREAM.md)에 보존했습니다. [LICENSE](LICENSE)의 AGPL-3.0 조건을 따릅니다.
