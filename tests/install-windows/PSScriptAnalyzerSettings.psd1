# PSScriptAnalyzer settings for install.ps1 and tests/install-windows.
# Default rules run; only Error and Warning findings fail the lint job.
@{
    Severity     = @('Error', 'Warning')
    ExcludeRules = @(
        # The test scripts print progress for a human reading the CI log; Write-Host is the
        # intended output channel there (it cannot pollute function return values).
        'PSAvoidUsingWriteHost',
        # Installer and test helpers named Set-/Remove-/Start-/Stop- change only the files and
        # registry value of the install being tested; -WhatIf/-Confirm would add nothing.
        'PSUseShouldProcessForStateChangingFunctions'
    )
}
