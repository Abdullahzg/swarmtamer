package classify

import (
	"strings"
	"testing"
)

// T-CLS-01: the classification table.
var cases = []struct {
	cmd   string
	class string // "" = must not be gated
}{
	// --- tests
	{"npm test", Test},
	{"npm t", Test},
	{"npm run test", Test},
	{"npm run test:unit -- --watch=false", Test},
	{"pnpm test", Test},
	{"pnpm -r test", Test},
	{"pnpm --filter web test", Test},
	{"yarn test", Test},
	{"yarn workspace api test", Test},
	{"bun test", Test},
	{"pytest", Test},
	{"pytest -v tests/", Test},
	{"pytest -x -q tests/unit", Test},
	{"python -m pytest -k slow", Test},
	{"python3 -m unittest discover", Test},
	{"py -3.12 -m pytest", Test},
	{"uv run pytest", Test},
	{"uv run --with hypothesis pytest tests", Test},
	{"poetry run pytest", Test},
	{"conda run -n ml pytest", Test},
	{"npx jest --ci", Test},
	{"npx jest@29 --ci", Test},
	{"npx vitest run", Test},
	{"pnpm exec vitest", Test},
	{"node --test", Test},
	{"node node_modules/.bin/jest --runInBand", Test},
	{"./node_modules/.bin/jest", Test},
	{`node_modules\.bin\jest.cmd --ci`, Test},
	{"go test ./...", Test},
	{"go test -v -run TestFoo ./internal/...", Test},
	{"cargo test", Test},
	{"cargo +nightly test --all-features", Test},
	{"cargo nextest run", Test},
	{"dotnet test", Test},
	{"mvn test", Test},
	{"mvn -q verify", Test},
	{"./gradlew test", Test},
	{`.\gradlew.bat connectedAndroidTest`, Test},
	{"gradle :app:test --tests com.x.Y", Test},
	{"ctest --output-on-failure", Test},
	{"make test", Test},
	{"make -C backend check", Test},
	{"tox -e py312", Test},
	{"bazel test //...", Test},
	{"swift test", Test},
	{"mix test", Test},
	{"flutter test", Test},
	{"deno test", Test},
	{"python manage.py test", Test},
	{"./run_tests.sh", Test},
	{"python run_tests.py --fast", Test},
	{"nx affected -t test", Test},
	{"xvfb-run -a npm test", Test},
	{"cross-env NODE_ENV=test jest", Test},
	{"dotenv -e .env.test -- npm test", Test},
	{"npm run ci", Test},

	// --- builds
	{"npm run build", Build},
	{"npm run build:prod", Build},
	{"pnpm build", Build},
	{"yarn build", Build},
	{"yarn workspaces foreach -A run build", Build},
	{"bun run build", Build},
	{"bun build ./src/index.ts --outdir dist", Build},
	{"tsc -b", Build},
	{"npx tsc -p tsconfig.build.json", Build},
	{"next build", Build},
	{"npx next build", Build},
	{"vite build", Build},
	{"webpack --mode production", Build},
	{"cargo build --release", Build},
	{"cargo b", Build},
	{"go build ./...", Build},
	{"go install ./cmd/...", Build},
	{"make", Build},
	{"make -j8", Build},
	{"make all", Build},
	{"make clean all", Build},
	{"cmake --build build --parallel", Build},
	{"ninja -C out/Default", Build},
	{"msbuild App.sln /p:Configuration=Release", Build},
	{"dotnet build -c Release", Build},
	{"dotnet publish", Build},
	{"./gradlew build", Build},
	{"./gradlew :app:assembleDebug", Build},
	{"gradle clean build", Build},
	{"mvn clean install", Build},
	{"mvn package -DskipTests", Build},
	{"bazel build //app:all", Build},
	{"turbo run build", Build},
	{"turbo run build test lint --filter=web", Build},
	{"nx build web", Build},
	{"nx run web:build:production", Build},
	{"nx run-many --target=build --all", Build},
	{"lerna run build", Build},
	{"ng build --configuration production", Build},
	{"python -m build", Build},
	{"python setup.py bdist_wheel", Build},
	{"swift build -c release", Build},
	{"xcodebuild -scheme App build", Build},
	{"flutter build apk", Build},
	{"./build.sh", Build},
	{"bash scripts/build.sh", Build},
	{`.\build.ps1 -Configuration Release`, Build},
	{"powershell -File build.ps1", Build},
	{"python build.py", Build},
	{"npm run build-storybook", Build},

	// --- checks
	{"tsc --noEmit", Check},
	{"npx tsc --noEmit -p .", Check},
	{"eslint .", Check},
	{"npx eslint src --ext .ts", Check},
	{"mypy src", Check},
	{"pyright", Check},
	{"python -m mypy .", Check},
	{"cargo clippy --all-targets", Check},
	{"cargo check", Check},
	{"go vet ./...", Check},
	{"golangci-lint run", Check},
	{"npm run lint", Check},
	{"npm run typecheck", Check},
	{"pnpm lint", Check},
	{"yarn type-check", Check},
	{"make lint", Check},
	{"next lint", Check},
	{"vue-tsc --noEmit", Check},

	// --- installs
	{"npm ci", Install},
	{"npm install", Install},
	{"npm i -D typescript", Install},
	{"npm install --legacy-peer-deps", Install},
	{"pnpm install --frozen-lockfile", Install},
	{"pnpm add zod", Install},
	{"yarn", Install},
	{"yarn install --immutable", Install},
	{"yarn add react", Install},
	{"bun install", Install},
	{"pip install -r requirements.txt", Install},
	{"pip3 install numpy", Install},
	{"python -m pip install -e .", Install},
	{"uv sync", Install},
	{"uv pip install -r requirements.txt", Install},
	{"poetry install", Install},
	{"cargo fetch", Install},
	{"bundle install", Install},
	{"go mod download", Install},
	{"go mod tidy", Install},
	{"dotnet restore", Install},
	{"sudo apt-get install -y build-essential", Install},
	{"conda env create -f environment.yml", Install},
	{"npx playwright install --with-deps", Install},
	{"composer install", Install},

	// --- browsers
	{"playwright test", Browser},
	{"npx playwright test --project=chromium", Browser},
	{"pnpm exec playwright test", Browser},
	{"cypress run", Browser},
	{"npx cypress run --headless", Browser},
	{"npm run e2e", Browser},
	{"npm run test:e2e", Browser},
	{"ng e2e", Browser},
	{"chromium --headless --dump-dom https://example.com", Browser},
	{"google-chrome --remote-debugging-port=9222", Browser},

	// --- containers
	{"docker build -t app .", Container},
	{"docker buildx build --platform linux/amd64 .", Container},
	{"docker compose up -d", Container},
	{"docker compose -f docker-compose.dev.yml up", Container},
	{"docker-compose up --build", Container},
	{"podman build .", Container},

	// --- engine
	{`Engine\Build\BatchFiles\RunUAT.bat BuildCookRun -project=Game.uproject`, Engine},
	{`"C:\UE_5.4\Engine\Build\BatchFiles\Build.bat" GameEditor Win64 Development`, Engine},
	{"UnrealBuildTool Game Win64 Shipping", Engine},
	{`UnrealEditor-Cmd.exe Game.uproject -run=cook`, Engine},
	{`"C:\Program Files\Unity\Hub\Editor\2022.3.1f1\Editor\Unity.exe" -batchmode -quit -executeMethod Build.Run`, Engine},

	// --- servers
	{"npm run dev", Server},
	{"npm start", Server},
	{"pnpm dev", Server},
	{"yarn start", Server},
	{"vite", Server},
	{"next dev", Server},
	{"npx next dev -p 3001", Server},
	{"uvicorn app:app --reload", Server},
	{"python -m uvicorn app:app", Server},
	{"flask run", Server},
	{"python manage.py runserver", Server},
	{"python -m http.server 8000", Server},
	{"tsc --watch", Server},
	{"webpack serve", Server},
	{"ng serve", Server},
	{"rails server", Server},
	{"npm run storybook", Server},

	// --- compound and shell forms
	{"cd web && npm test", Test},
	{"cd web; npm run build", Build},
	{"CI=1 npm test", Test},
	{"FOO=bar BAZ=1 cargo build", Build},
	{"npm ci && npm run build && npm test", Build},
	{"npm run lint && npm test", Test},
	{"npm test | tee test.log", Test},
	{"npm test 2>&1 | tail -20", Test},
	{"npm test > out.txt 2>&1", Test},
	{"time npm test", Test},
	{"timeout 600 pytest", Test},
	{"env NODE_OPTIONS=--max-old-space-size=4096 npm run build", Build},
	{"(cd api && go test ./...)", Test},
	{"bash -c 'npm test'", Test},
	{"bash -lc \"cd app && npm run build\"", Build},
	{"sh -c \"pytest -q\"", Test},
	{"if npm test; then echo ok; fi", Test},
	{"for d in a b; do make -C $d; done", Build},
	{"git pull && npm install", Install},
	{"wsl -d Ubuntu npm test", Test},
	{"wsl -e bash -lc \"npm test\"", Test},

	// --- PowerShell and cmd forms
	{"npm test; npm run build", Build},
	{"$env:CI=1; npm test", Test},
	{"Set-Location web; npm test", Test},
	{"& npm test", Test},
	{`& "C:\Program Files\nodejs\npm.cmd" run build`, Build},
	{"npm.cmd run build", Build},
	{"python.exe -m pytest", Test},
	{"cmd /c npm test", Test},
	{`cmd /c "cd web && npm run build"`, Build},
	{`powershell -NoProfile -Command "npm test"`, Test},
	{"npm test 2>&1 | Out-String", Test},
	{"if ($LASTEXITCODE -eq 0) { npm run build }", Build},
	{"npm run build | Select-String error", Build},
	{`cargo.exe build --release`, Build},

	// --- look-alikes that must NOT match
	{"npm --version", ""},
	{"npm -v", ""},
	{"npm run", ""},
	{"npm ls", ""},
	{"npm view react version", ""},
	{"npm outdated", ""},
	{"npm config get registry", ""},
	{"npm pkg get scripts", ""},
	{"npm init -y", ""},
	{"npm run format", ""},
	{"npm run clean", ""},
	{"npm run prepare", ""},
	{"npm test --help", ""},
	{"npx --version", ""},
	{"npx prettier --check .", ""},
	{"pnpm list", ""},
	{"pnpm store path", ""},
	{"yarn --version", ""},
	{"yarn why react", ""},
	{"cargo --help", ""},
	{"cargo --version", ""},
	{"cargo fmt", ""},
	{"cargo tree", ""},
	{"cargo new app", ""},
	{`echo "npm test"`, ""},
	{"echo npm test", ""},
	{`git commit -m "npm test"`, ""},
	{`git commit -m "fix: cargo build"`, ""},
	{"cat package.json | grep test", ""},
	{`grep -r "cargo build" .`, ""},
	{"rg pytest", ""},
	{"which pytest", ""},
	{"man make", ""},
	{"pytest --version", ""},
	{"pytest --collect-only", ""},
	{"python -c \"import pytest\"", ""},
	{"python script.py", ""},
	{"python -m venv .venv", ""},
	{"python --version", ""},
	{"pip --version", ""},
	{"pip list", ""},
	{"pip show requests", ""},
	{"pip freeze", ""},
	{"uv --version", ""},
	{"uv venv", ""},
	{"go version", ""},
	{"go env", ""},
	{"go fmt ./...", ""},
	{"go list ./...", ""},
	{"go mod init example.com/x", ""},
	{"go run .", ""},
	{"make --version", ""},
	{"make -n all", ""},
	{"make clean", ""},
	{"make help", ""},
	{"cmake -S . -B build", ""},
	{"cmake --version", ""},
	{"tsc --version", ""},
	{"tsc --init", ""},
	{"jest --showConfig", ""},
	{"jest --help", ""},
	{"eslint --print-config src/a.ts", ""},
	{"docker ps", ""},
	{"docker images", ""},
	{"docker logs web", ""},
	{"docker compose ps", ""},
	{"docker compose down", ""},
	{"docker version", ""},
	{"gradle --version", ""},
	{"gradle tasks", ""},
	{"./gradlew --stop", ""},
	{"mvn --version", ""},
	{"dotnet --info", ""},
	{"dotnet --list-sdks", ""},
	{"node -v", ""},
	{"node script.js", ""},
	{"node server.js", ""},
	{"git status", ""},
	{"git checkout -b build", ""},
	{"git log --oneline -5", ""},
	{"ls build/", ""},
	{"cat Makefile", ""},
	{"rm -rf build dist", ""},
	{"mkdir build", ""},
	{"cd build", ""},
	{"touch test.txt", ""},
	{"test -f package.json", ""},
	{"[ -d node_modules ]", ""},
	{"curl -fsSL https://example.com/install.sh", ""},
	{"code .", ""},
	{"prettier --write .", ""},
	{"ruff check .", ""},
	{"black .", ""},
	{"nx graph", ""},
	{"turbo --version", ""},
	{"just --list", ""},
	{"playwright --version", ""},
	{"playwright show-report", ""},
	{"cypress verify", ""},
	{"flutter doctor", ""},
	{"bazel version", ""},
	{"bazel query //...", ""},
	{"swift --version", ""},
	{"./configure", ""},
	{"./run.sh", ""},
	{"./deploy.sh", ""},
	{"Get-ChildItem build", ""},
	{"Remove-Item -Recurse -Force build", ""},
	{`Write-Host "npm run build"`, ""},
	{`Select-String -Pattern "pytest" README.md`, ""},
	{"Get-Content package.json | ConvertFrom-Json", ""},
	{"flask db upgrade", ""},
	{"unity -version", ""},
	{"docker run --rm alpine echo hi", ""},
	{"swarmtamer top", ""},
	{"swarmtamer-sim hog --mb 100", ""},
	{"", ""},
	{"   ", ""},
}

func TestClassificationTable(t *testing.T) {
	if len(cases) < 120 {
		t.Fatalf("T-CLS-01 needs at least 120 command strings, have %d", len(cases))
	}
	heavy, light := 0, 0
	for _, c := range cases {
		got := Classify(c.cmd)
		if got.Class != c.class {
			t.Errorf("Classify(%q) = %q, want %q", c.cmd, got.Class, c.class)
		}
		if got.Heavy() {
			heavy++
			if got.EstMB <= 0 || got.Sig == "" {
				t.Errorf("Classify(%q): heavy result needs an estimate and a signature: %+v", c.cmd, got)
			}
		} else {
			light++
		}
	}
	t.Logf("%d command strings: %d heavy, %d not heavy", len(cases), heavy, light)
}

func TestClassProperties(t *testing.T) {
	if r := Classify("UnrealBuildTool Game Win64 Shipping"); !r.Exclusive || r.EstMB != 4096 {
		t.Errorf("engine builds are exclusive with a 4 GB estimate: %+v", r)
	}
	if r := Classify("npm run dev"); !r.Server || r.EstMB != 512 {
		t.Errorf("dev servers are the server class: %+v", r)
	}
	if r := Classify("npm ci && npm run build && npm test"); r.Sig != "npm run build" {
		t.Errorf("compound command signature should be the heaviest part, got %q", r.Sig)
	}
	if r := Classify("cargo test --release"); r.Sig != "cargo test" {
		t.Errorf("signature = %q, want cargo test", r.Sig)
	}
}

func TestSimHogRule(t *testing.T) {
	if r := Classify("/repo/bin/swarmtamer-sim hog --mb 100 --class build --tag a01-j1"); r.Class != Build {
		t.Errorf("sim hog with --class build = %q", r.Class)
	}
	if r := Classify(`"C:\repo\bin\swarmtamer.exe" __sim hog --class=test --mb 50`); r.Class != Test {
		t.Errorf("demo hog with --class=test = %q", r.Class)
	}
	if r := Classify("swarmtamer-sim agent --name a01 --class build"); r.Heavy() {
		t.Errorf("a sim agent is not a heavy command: %+v", r)
	}
}

func TestCustomClasses(t *testing.T) {
	c, bad := New([]Custom{
		{Name: "build", Match: []string{"^turbo run build"}, EstimateMB: 2500},
		{Name: "test", EstimateMB: 700},
		{Name: "sim", Match: []string{"^mytool crunch"}, EstimateMB: 300},
		{Name: "broken", Match: []string{"("}},
	})
	if len(bad) != 1 {
		t.Errorf("one invalid pattern expected, got %v", bad)
	}
	if r := c.Classify("turbo run build --filter=web"); r.Class != Build || r.EstMB != 2500 {
		t.Errorf("custom match: %+v", r)
	}
	if r := c.Classify("cargo build"); r.Class != Build || r.EstMB != 1536 {
		t.Errorf("other builds keep the default estimate: %+v", r)
	}
	if r := c.Classify("npm test"); r.EstMB != 700 {
		t.Errorf("class default override: %+v", r)
	}
	if r := c.Classify("mytool crunch data.csv"); r.Class != "sim" || r.EstMB != 300 {
		t.Errorf("new class: %+v", r)
	}
	if r := c.Classify("mytool --help"); r.Heavy() {
		t.Errorf("unmatched command of a custom tool must not be heavy: %+v", r)
	}
}

func TestNeverPanicsOnJunk(t *testing.T) {
	junk := []string{`"`, `'`, `&&`, `||`, `;;;`, `$(`, "`", `\`, `npm "`, `a | | b`, `((((`, strings.Repeat("x ", 5000),
		"npm\x00test", `cmd /c "`, `bash -c`, `python -m`, `& `, `npx`, `sudo`, `env`, strings.Repeat("a", 100000)}
	for _, j := range junk {
		_ = Classify(j) // must not panic
	}
}

func BenchmarkClassifyLight(b *testing.B) {
	for i := 0; i < b.N; i++ {
		Classify("git status --short && ls -la src/components")
	}
}

func BenchmarkClassifyHeavy(b *testing.B) {
	for i := 0; i < b.N; i++ {
		Classify("cd web && CI=1 npm run build 2>&1 | tail -40")
	}
}
