# Share from Windows

`install.sh` is for macOS and Linux. On Windows 10 or 11, install `ct-agent` from PowerShell. These steps download the agent for this PC and `SHA256SUMS` into `~\.communitytokens\bin`, refuse a download whose checksum does not match, then enroll and serve. Replace `CODE` with the code from [Share your computer](https://communitytokens.org/#share-your-computer).

The steps download from the site, so they trust the site. To trust a [GitHub release](https://github.com/economyofwisdom/communitytokens.org/releases) instead, set `$from` to the release's download address, `https://github.com/economyofwisdom/communitytokens.org/releases/download/vX.Y.Z` with the release's tag, so the agent and `SHA256SUMS` both come from the release ([ADR 0046](adr/0046-install-sh-carries-the-checksums-of-the-release-it-names.md)). With [gh](https://cli.github.com) 2.49.0 or later, `gh attestation verify "$dir\$file.download" -R economyofwisdom/communitytokens.org` before the `Move-Item` line also checks that the release workflow of this repository built it.

```powershell
$from = 'https://communitytokens.org/dl'
$ProgressPreference = 'SilentlyContinue'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$file = "ct-agent-windows-$arch.exe"
$dir = Join-Path $HOME '.communitytokens\bin'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
Invoke-WebRequest "$from/SHA256SUMS" -OutFile "$dir\SHA256SUMS"
Invoke-WebRequest "$from/$file" -OutFile "$dir\$file.download"
$want = (Get-Content "$dir\SHA256SUMS" | Where-Object { $_ -match "^([0-9a-f]{64})  $([regex]::Escape($file))$" } | ForEach-Object { $Matches[1] })
$got = (Get-FileHash "$dir\$file.download" -Algorithm SHA256).Hash.ToLower()
if (-not $want -or $got -ne $want) { Remove-Item "$dir\$file.download"; throw "$file does not match SHA256SUMS; nothing was installed" }
Move-Item -Force "$dir\$file.download" "$dir\ct-agent.exe"
& "$dir\ct-agent.exe" enroll CODE
& "$dir\ct-agent.exe" run
```

To serve again later, run `~\.communitytokens\bin\ct-agent.exe run`. Ctrl-C stops it at once, and Ctrl-Break lets the calls in flight finish first. An app that supervises `ct-agent` on Windows passes inherited handle values to `--token-fd` and `--engine-key-fd`, and drains it with Ctrl-Break; [docs/architecture/3-components-agent.md](architecture/3-components-agent.md#on-windows) has the details.
