# Lists the commands in PowerShell texts with PowerShell's own parser. It
# parses the texts and never runs them. The input is a JSON list of texts in
# the file that -Path names, and the output is a JSON list with one item each.
param([string]$Path)
$ErrorActionPreference = 'Stop'
$texts = [System.IO.File]::ReadAllText($Path) | ConvertFrom-Json
$found = foreach ($text in $texts) {
    $tokens = $null
    $errors = $null
    $tree = [System.Management.Automation.Language.Parser]::ParseInput([string]$text, [ref]$tokens, [ref]$errors)
    $names = @(foreach ($command in $tree.FindAll({ param($node) $node -is [System.Management.Automation.Language.CommandAst] }, $true)) {
            [string]$command.GetCommandName()
        })
    @{ errors = $errors.Count; names = $names }
}
ConvertTo-Json -InputObject @($found) -Depth 4 -Compress
