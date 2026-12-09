# The second local account that peer's tests of one run as (peer/secondaccount_windows_test.go),
# made by prepare.sh for one job alone and deleted by cleanup.sh on every path. Its name and its
# password are new each run, from .NET's cryptographic random source; the password is masked
# before its first use, reaches go test through GITHUB_ENV alone, and is never printed. A job whose
# account was never made is red: the tests fail.
param(
  [Parameter(Mandatory)]
  [ValidateSet('make', 'delete')]
  [string]$Do
)

if ($Do -eq 'make') {
  $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
  $b = [byte[]]::new(6); $rng.GetBytes($b)
  $name = 'gs' + [System.Convert]::ToHexString($b).ToLowerInvariant()
  "TESTENV_OTHER_ACCOUNT=$name" >> $env:GITHUB_ENV
  $p = [byte[]]::new(9); $rng.GetBytes($p)
  $pw = [System.Convert]::ToBase64String($p) -replace '[+/]', 'x'
  $pw = $pw.Substring(0, 11) + 'aZ7'
  "::add-mask::$pw"
  net user $name $pw /add /expires:never > $null
  if ($LASTEXITCODE -ne 0) {
    "net user did not add the second account $name, exit $LASTEXITCODE"; exit 1
  }
  "TESTENV_OTHER_ACCOUNT_PASSWORD=$pw" >> $env:GITHUB_ENV
  "made the second account $name"
  exit 0
}

# delete: blanks the password for the steps after this, then deletes the account if it was made.
"TESTENV_OTHER_ACCOUNT_PASSWORD=" >> $env:GITHUB_ENV
$name = $env:TESTENV_OTHER_ACCOUNT
if (-not $name) { "no second account was named"; exit 0 }
net user $name > $null 2>&1
if ($LASTEXITCODE -ne 0) { "no second account $name was added"; exit 0 }
net user $name /delete > $null
if ($LASTEXITCODE -ne 0) {
  "net user did not delete the second account $name, exit $LASTEXITCODE"; exit 1
}
"deleted the second account $name"
