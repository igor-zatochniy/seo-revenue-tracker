# Goes the way of a person: installs the program, opens it and the demo in their
# windows, installs over the open program, and removes it.
param([Parameter(Mandatory)][string]$Installer, [string]$Pictures = '')
$ErrorActionPreference = 'Stop'

$folder = "$env:LOCALAPPDATA\Programs\SEO Revenue Tracker"
$program = "$folder\SEO Revenue Tracker.exe"
$data = "$env:LOCALAPPDATA\SEO Revenue Tracker"
$registration = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\SEO Revenue Tracker'
$shortcut = "$([Environment]::GetFolderPath('Programs'))\SEO Revenue Tracker.lnk"

function Assert([bool]$Condition, [string]$Message) {
    if ($Condition) { Write-Host "OK    $Message"; return }
    Get-ChildItem "$data\logs", "$data\demo\logs" -ErrorAction SilentlyContinue | ForEach-Object { Write-Host "--- $($_.FullName)"; Get-Content $_ -Tail 40 }
    throw "FAIL  $Message"
}

function Run([string]$File, [string]$Arguments) {
    $process = Start-Process -FilePath $File -ArgumentList $Arguments -PassThru
    if (-not $process.WaitForExit(180000)) { throw "$File did not end in time" }
    return $process.ExitCode
}

function Get-Processes { @(Get-Process 'SEO Revenue Tracker', 'postgres' -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$folder\*" }) }

# Opens the program and waits until its pages answer. Gives their address.
function Open-Program([string]$Place, [string]$Arguments) {
    $started = Get-Date
    if ($Arguments) { Start-Process -FilePath $program -ArgumentList $Arguments } else { Start-Process -FilePath $program }
    while (((Get-Date) - $started).TotalSeconds -lt 180) {
        Start-Sleep -Milliseconds 500
        if (-not (Test-Path "$Place\settings.json")) { continue }
        $settings = Get-Content "$Place\settings.json" -Raw | ConvertFrom-Json
        if (-not $settings.web_port) { continue }
        $address = "http://127.0.0.1:$($settings.web_port)"
        try { if ((Invoke-WebRequest "$address/ready" -UseBasicParsing -TimeoutSec 3).StatusCode -ne 200) { continue } } catch { continue }
        Write-Host "      ready in $([int]((Get-Date) - $started).TotalSeconds) s"
        return $address
    }
    Assert $false "the program opened ($Place)"
}

# The first start of WebView2 can be slower than the program itself.
function Test-Window([string]$Place) {
    for ($i = 0; $i -lt 120; $i++) {
        if ((Test-Path "$Place\logs\program.log") -and (Select-String -Path "$Place\logs\program.log" -Pattern 'The window is open' -Quiet)) { return $true }
        Start-Sleep -Milliseconds 500
    }
    return $false
}

function Save-Screen([string]$Name) {
    if (-not $Pictures) { return }
    try {
        Add-Type -AssemblyName System.Windows.Forms, System.Drawing
        $area = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
        $bitmap = New-Object System.Drawing.Bitmap $area.Width, $area.Height
        [System.Drawing.Graphics]::FromImage($bitmap).CopyFromScreen($area.Location, [System.Drawing.Point]::Empty, $area.Size)
        $null = New-Item -ItemType Directory -Force $Pictures
        $bitmap.Save("$Pictures\$Name.png", [System.Drawing.Imaging.ImageFormat]::Png)
    } catch { Write-Host "      no picture: $_" }
}

if (Test-Path $data) { throw "This computer has data of SEO Revenue Tracker already: $data" }

Assert ((Run $Installer '/S') -eq 0) 'the installer ended without an error'
Assert (Test-Path $program) 'the program is there'
Assert (Test-Path $shortcut) 'it is in the Start menu'
Assert ((Get-Item "$([Environment]::GetFolderPath('Programs'))\SEO Revenue Tracker *.lnk").Count -eq 1) 'the demo is there, too'
Assert ((Get-ItemProperty $registration).DisplayName -eq 'SEO Revenue Tracker') 'it is in the list of installed programs'

$address = Open-Program $data ''
Assert ((Invoke-WebRequest "$address/" -UseBasicParsing).Content -match '/connect/client') 'the first screen asks for a key to Google'
Assert (Test-Window $data) 'the program has a window'
Start-Sleep -Seconds 4
Save-Screen 'connect'
$secret = (Get-Content "$data\settings.json" -Raw | ConvertFrom-Json).database_password

$demo = Open-Program "$data\demo" 'demo'
Assert ((Invoke-WebRequest "$demo/" -UseBasicParsing).Content -match 'class="hero-value') 'the demo shows its numbers'
Assert (Test-Window "$data\demo") 'the demo has a window of its own'
Start-Sleep -Seconds 8
Save-Screen 'demo'

$second = Start-Process -FilePath $program -PassThru
Assert ($second.WaitForExit(20000)) 'a second start only shows the open window'

Assert ((Run $Installer '/S') -eq 0) 'installing over the open program ended without an error'
Assert ((Get-Processes).Count -eq 0) 'the program, the demo, and their databases closed before that'
$null = Open-Program $data ''
Assert ((Get-Content "$data\settings.json" -Raw | ConvertFrom-Json).database_password -eq $secret) 'the data is still there'

Assert ((Run "$folder\uninstall.exe" "/S _?=$folder") -eq 0) 'removing ended without an error'
Assert ((Get-Processes).Count -eq 0) 'nothing runs after that'
Assert (-not (Test-Path $program)) 'the program is gone'
Assert (-not (Test-Path $shortcut)) 'it is not in the Start menu'
Assert (-not (Test-Path $registration)) 'it is not in the list of installed programs'
Assert (Test-Path "$data\database\PG_VERSION") 'the data stayed, because nobody asked to delete it'
Remove-Item $data -Recurse -Force
