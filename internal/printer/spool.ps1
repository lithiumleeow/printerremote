# Windows PowerShell 5.1, running in the desktop user's session.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

try {
    Add-Type -AssemblyName System.Drawing
    if ($env:PB_ACTION -eq 'list') {
        $virtual = @(Get-Printer | Where-Object { $_.PortName -like 'PrintBridge_*' } | ForEach-Object { $_.Name })
        $names = @([System.Drawing.Printing.PrinterSettings]::InstalledPrinters | Where-Object { $_ -notin $virtual -and !($_.StartsWith('印桥 - ')) })
        [Console]::Write((ConvertTo-Json -InputObject $names -Compress))
        exit 0
    }

    Add-Type -AssemblyName System.Runtime.WindowsRuntime
    $null = [Windows.Storage.StorageFile, Windows.Storage, ContentType=WindowsRuntime]
    $null = [Windows.Data.Pdf.PdfDocument, Windows.Data.Pdf, ContentType=WindowsRuntime]
    $null = [Windows.Data.Pdf.PdfPageRenderOptions, Windows.Data.Pdf, ContentType=WindowsRuntime]
    $null = [Windows.Storage.Streams.InMemoryRandomAccessStream, Windows.Storage.Streams, ContentType=WindowsRuntime]
    $asTask = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
        $_.Name -eq 'AsTask' -and $_.IsGenericMethod -and
        $_.GetParameters().Count -eq 1 -and
        $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
    } | Select-Object -First 1

    # PowerShell 5.1 cannot select the non-generic WinRT overload by itself.
    $asAction = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
        $_.Name -eq 'AsTask' -and !$_.IsGenericMethod -and
        $_.GetParameters().Count -eq 1 -and
        $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncAction'
    } | Select-Object -First 1
    $asStream = [System.IO.WindowsRuntimeStreamExtensions].GetMethods() | Where-Object {
        $_.Name -eq 'AsStreamForRead' -and $_.GetParameters().Count -eq 1
    } | Select-Object -First 1

    function Wait-Result($operation, [Type] $type) {
        $task = $asTask.MakeGenericMethod($type).Invoke($null, @($operation))
        $task.GetAwaiter().GetResult()
    }

    $file = Wait-Result ([Windows.Storage.StorageFile]::GetFileFromPathAsync($env:PB_PDF)) ([Windows.Storage.StorageFile])
    $pdf = Wait-Result ([Windows.Data.Pdf.PdfDocument]::LoadFromFileAsync($file)) ([Windows.Data.Pdf.PdfDocument])
    if ($pdf.PageCount -lt 1) { throw 'Empty PDF' }

    $doc = [System.Drawing.Printing.PrintDocument]::new()
    $doc.PrinterSettings.PrinterName = $env:PB_PRINTER
    if (!$doc.PrinterSettings.IsValid) { throw 'Printer unavailable' }
    $doc.DocumentName = 'PrintBridge'
    $doc.PrintController = [System.Drawing.Printing.StandardPrintController]::new()
    # Many printer drivers silently ignore Copies above MaximumCopies.
    $copies = [int]$env:PB_COPIES
    if ($copies -le $doc.PrinterSettings.MaximumCopies) {
        $doc.PrinterSettings.Copies = $copies
        $copies = 1
    } else {
        $doc.PrinterSettings.Copies = 1
    }

    $script:index = 0
    $script:failure = $null
    $doc.add_QueryPageSettings({
        param($sender, $e)
        try {
            $page = $pdf.GetPage($script:index)
            try { $e.PageSettings.Landscape = $page.Size.Width -gt $page.Size.Height }
            finally { $page.Dispose() }
        } catch {
            $script:failure = $_.Exception
            $e.Cancel = $true
        }
    })
    $doc.add_PrintPage({
        param($sender, $e)
        $page = $memory = $stream = $image = $null
        try {
            $page = $pdf.GetPage($script:index)
            $memory = [Windows.Storage.Streams.InMemoryRandomAccessStream]::new()
            $opts = [Windows.Data.Pdf.PdfPageRenderOptions]::new()
            # PDF dimensions are in 96 dpi units. Bound memory for large drawings.
            $scale = [Math]::Min(300.0 / 96.0, 4096.0 / [Math]::Max($page.Size.Width, $page.Size.Height))
            $opts.DestinationWidth = [Math]::Max(1, [int]($page.Size.Width * $scale))
            $opts.DestinationHeight = [Math]::Max(1, [int]($page.Size.Height * $scale))
            $render = $page.RenderToStreamAsync($memory, $opts)
            $null = $asAction.Invoke($null, @($render)).GetAwaiter().GetResult()
            $memory.Seek(0)
            $stream = $asStream.Invoke($null, @($memory))
            $image = [System.Drawing.Image]::FromStream($stream)
            # StandardPrintController's origin is the top left of the printable area.
            $area = $e.PageSettings.PrintableArea
            $fit = [Math]::Min($area.Width / $image.Width, $area.Height / $image.Height)
            $w = $image.Width * $fit
            $h = $image.Height * $fit
            $dest = [System.Drawing.RectangleF]::new(($area.Width-$w)/2, ($area.Height-$h)/2, $w, $h)
            $e.Graphics.DrawImage($image, $dest)
            $script:index++
            $e.HasMorePages = $script:index -lt $pdf.PageCount
        } catch {
            $script:failure = $_.Exception
            $e.Cancel = $true
        } finally {
            if ($image) { $image.Dispose() }
            if ($stream) { $stream.Dispose() } elseif ($memory) { $memory.Dispose() }
            if ($page) { $page.Dispose() }
        }
    })
    try {
        for ($i = 0; $i -lt $copies; $i++) {
            $script:index = 0
            $doc.Print()
            if ($script:failure) { throw $script:failure }
            if ($script:index -ne $pdf.PageCount) { throw 'Printing interrupted' }
        }
    } finally { $doc.Dispose() }
} catch {
    [Console]::Error.WriteLine($_.Exception.GetBaseException().Message)
    exit 1
}
