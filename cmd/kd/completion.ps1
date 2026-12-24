# kd completion for PowerShell 7 (pwsh), printed by `kd --completion pwsh`.
# Load it from $PROFILE with:
#     kd --completion pwsh | Out-String | Invoke-Expression
Register-ArgumentCompleter -Native -CommandName kd, kd.exe -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)

    # kd gets the words before the cursor and the word being typed, even when
    # that is empty, and prints "token" or "token:description" lines.
    $words = @($commandAst.CommandElements |
        Where-Object { $_.Extent.EndOffset -le $cursorPosition } |
        ForEach-Object { $_.Extent.Text })
    if ($wordToComplete -ne '' -and $words.Count -gt 1) {
        $words = @($words | Select-Object -SkipLast 1)
    }
    $request = @($words | Select-Object -Skip 1) + $wordToComplete

    # kd writes UTF-8. Decoding it with another console code page, such as
    # 936 on Chinese Windows, garbles the descriptions and can join lines.
    $encoding = [Console]::OutputEncoding
    try {
        [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
        $lines = & $words[0] @request --generate-shell-completion 2>$null
    } finally {
        [Console]::OutputEncoding = $encoding
    }

    # PowerShell adds no space after any completion, so fragments of several
    # words and whole words are inserted alike. A word's description is its
    # definition and a fragment's starts with "+"; the menu (MenuComplete,
    # Ctrl+Space) shows the selected candidate's description below it.
    $lines | ForEach-Object {
        $token, $description = $_ -split ':', 2
        if ($token -and $token.StartsWith($wordToComplete, [StringComparison]::OrdinalIgnoreCase)) {
            if ($description -and -not $token.StartsWith('-')) {
                $description = $description -replace '^\+', ''
            }
            if (-not $description) { $description = $token }
            [System.Management.Automation.CompletionResult]::new($token, $token, 'ParameterValue', $description)
        }
    }
}
