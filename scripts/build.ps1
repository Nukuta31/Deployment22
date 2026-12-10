$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force -Path .\bin | Out-Null
$env:CGO_ENABLED = '0'
go build -o .\bin\controller.exe .\cmd\controller
go build -o .\bin\agent.exe .\cmd\agent
go build -o .\bin\payload.exe .\cmd\payload
Write-Host 'Готово: bin\controller.exe, agent.exe, payload.exe'
