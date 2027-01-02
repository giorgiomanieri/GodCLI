package setup

// quiet: Windows PowerShell 5 downloads many times slower while it draws its progress bar, and
// older Windows do not offer TLS 1.2 by themselves.
const quiet = `$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'; ` +
	`[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12; `

// ClaudeScript is Claude Code's native installer, which needs no Node.js and checks what it
// downloads (https://code.claude.com/docs/en/setup).
const ClaudeScript = quiet + `irm https://claude.ai/install.ps1 | iex`

// CodexScript is Codex's own installer (github.com/openai/codex, "Installing Codex CLI"): for this
// user, no Node.js, and it checks what it downloads.
const CodexScript = quiet + `$env:CODEX_NON_INTERACTIVE = '1'; irm https://chatgpt.com/codex/install.ps1 | iex`

// GitScript downloads the latest Git for Windows installer from its GitHub release, compares it
// with the checksum GitHub publishes, and runs it silently for this user only.
const GitScript = quiet +
	`$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { '64-bit' }; ` +
	`$r = Invoke-RestMethod -UseBasicParsing https://api.github.com/repos/git-for-windows/git/releases/latest; ` +
	`$a = $r.assets | Where-Object { $_.name -match ('^Git-[0-9.]+-' + $arch + '\.exe$') } | Select-Object -First 1; ` +
	`if (-not $a) { throw 'Git installer not found: https://git-scm.com/download/win' }; ` +
	`$d = Join-Path $env:TEMP ('godcli-git-' + [guid]::NewGuid()); $null = New-Item -ItemType Directory $d; ` +
	`try { $f = Join-Path $d $a.name; Write-Host ('Download ' + $a.name + ' ...'); ` +
	`Invoke-WebRequest -UseBasicParsing $a.browser_download_url -OutFile $f; ` +
	`if (('sha256:' + (Get-FileHash $f -Algorithm SHA256).Hash) -ne $a.digest) { throw 'The Git installer does not match its checksum' }; ` +
	`Write-Host 'Install Git for Windows ...'; ` +
	`$p = Start-Process -Wait -PassThru $f -ArgumentList '/VERYSILENT','/SUPPRESSMSGBOXES','/NORESTART','/SP-','/CURRENTUSER'; ` +
	`if ($p.ExitCode -ne 0) { throw ('The Git installer ended with code ' + $p.ExitCode) } } ` +
	`finally { Remove-Item $d -Recurse -Force -ErrorAction SilentlyContinue }; Write-Host 'Git for Windows installed.'`
