$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$driver = 'Microsoft Print To PDF'
$port = 'PrintBridge_' + $key
$queue = 'pb' + $key
if ($key -cnotmatch '^[a-f0-9]{24}$' -or !$name.StartsWith('印桥 - ')) { exit 30 }
try {
    $q = Get-Printer | Where-Object { $_.Name -eq $name }
    $p = Get-PrinterPort | Where-Object { $_.Name -eq $port }
    if ($q -and ($q.DriverName -ne $driver -or $q.PortName -ne $port)) { exit 31 }
    if ($p -and ($p.PrinterHostAddress -ne '127.0.0.1' -or $p.LprQueueName -ne $queue)) { exit 32 }
    if ($remove) {
        if ($q) {
            if (Get-PrintJob -PrinterName $name) { exit 33 }
            Remove-Printer -Name $name
        }
        if ($p) {
            # The spooler can still hold a port briefly after Remove-Printer returns.
            for ($attempt = 0; $attempt -lt 20; $attempt++) {
                Start-Sleep -Milliseconds 800
                $tcp = Get-CimInstance Win32_TCPIPPrinterPort | Where-Object { $_.Name -eq $port }
                if (!$tcp) { break }
                if ($tcp.HostAddress -ne '127.0.0.1' -or $tcp.Queue -ne $queue) { exit 32 }
                if (Get-Printer | Where-Object { $_.PortName -eq $port }) { continue }
                try { $tcp | Remove-CimInstance } catch {
                    if ($attempt -eq 19) { throw }
                }
            }
            if (Get-CimInstance Win32_TCPIPPrinterPort | Where-Object { $_.Name -eq $port }) { exit 39 }
        }
        exit 0
    }
    if (!(Get-PrinterDriver -Name $driver -ErrorAction SilentlyContinue)) { exit 34 }
    if (!$p) {
        try {
            Add-PrinterPort -Name $port -LprHostAddress '127.0.0.1' -LprQueueName $queue -LprByteCounting
        } catch { [Console]::Error.WriteLine($_.Exception.Message); exit 35 }
    }
    if (!$q) {
        try {
            Add-Printer -Name $name -DriverName $driver -PortName $port -Shared:$false
        } catch {
            [Console]::Error.WriteLine($_.Exception.Message)
            if (!$p) { Remove-PrinterPort -Name $port -ErrorAction SilentlyContinue }
            exit 36
        }
    }
    exit 0
} catch { [Console]::Error.WriteLine($_.Exception.Message); exit 37 }
