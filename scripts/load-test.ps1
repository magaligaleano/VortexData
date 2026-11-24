param(
    [int]$Rows = 250000,
    [string]$BaseUrl = "http://localhost:3000",
    [int]$TimeoutSeconds = 600
)

$ErrorActionPreference = "Stop"

$email = "load$(Get-Random)@example.com"
$password = "una-clave-de-8-caracteres"

$registered = Invoke-RestMethod `
    -Uri "$BaseUrl/auth/register" `
    -Method Post `
    -ContentType "application/json" `
    -Body (@{ email = $email; password = $password } | ConvertTo-Json -Compress)

$token = $registered.token
$csvPath = Join-Path $env:TEMP "vortexdata-load-$Rows.csv"
$started = [Diagnostics.Stopwatch]::StartNew()
$writer = [IO.StreamWriter]::new($csvPath, $false, [Text.UTF8Encoding]::new($false))
try {
    $writer.WriteLine("id,name,amount")
    for ($row = 1; $row -le $Rows; $row++) {
        if ($row % 10 -eq 0) {
            $writer.WriteLine("$row,,")
        } else {
            $writer.WriteLine("$row,User$row,$row")
        }
    }
} finally {
    $writer.Dispose()
}
$generationMilliseconds = $started.ElapsedMilliseconds

$uploadStarted = [Diagnostics.Stopwatch]::StartNew()
$jobJson = curl.exe -sS `
    -H "Authorization: Bearer $token" `
    -F "file=@$csvPath" `
    "$BaseUrl/jobs"
if ($LASTEXITCODE -ne 0) {
    throw "CSV upload failed"
}
$job = $jobJson | ConvertFrom-Json
$uploadMilliseconds = $uploadStarted.ElapsedMilliseconds

$pollStarted = [Diagnostics.Stopwatch]::StartNew()
$status = $null
while ($pollStarted.Elapsed.TotalSeconds -lt $TimeoutSeconds) {
    Start-Sleep -Milliseconds 500
    $status = Invoke-RestMethod `
        -Uri "$BaseUrl/jobs/$($job.id)" `
        -Headers @{ Authorization = "Bearer $token" }
    if ($status.status -in @("COMPLETED", "FAILED")) {
        break
    }
}

$totalMilliseconds = $started.ElapsedMilliseconds
if ($null -eq $status -or $status.status -notin @("COMPLETED", "FAILED")) {
    throw "Load test timed out after $TimeoutSeconds seconds"
}

Remove-Item -LiteralPath $csvPath -Force -ErrorAction SilentlyContinue

[PSCustomObject]@{
    rowsRequested = $Rows
    status = $status.status
    attemptCount = $status.attemptCount
    totalRows = $status.totalRows
    validRows = $status.validRows
    invalidRows = $status.invalidRows
    generationMilliseconds = $generationMilliseconds
    uploadMilliseconds = $uploadMilliseconds
    processingMilliseconds = $pollStarted.ElapsedMilliseconds
    totalMilliseconds = $totalMilliseconds
    jobId = $status.id
} | Format-List
