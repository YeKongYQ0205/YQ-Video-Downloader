using namespace System.Drawing

# Match the rounded check and status colours in the desktop app. Keep all
# labels as native text so they can follow the Windows dialog font and DPI.
function New-YQWizardArt([string]$Directory) {
    foreach ($dark in @($false, $true)) {
        $name = if ($dark) { 'wizard-done-dark.png' } else { 'wizard-done.png' }
        $ink = if ($dark) { '#62d9a9' } else { '#087b58' }
        $fill = if ($dark) { '#16352f' } else { '#e0f5ed' }
        $bitmap = [Bitmap]::new(192,192)
        $graphics = [Graphics]::FromImage($bitmap)
        $brush = [SolidBrush]::new([ColorTranslator]::FromHtml($fill))
        $pen = [Pen]::new([ColorTranslator]::FromHtml($ink), 13)
        try {
            $graphics.SmoothingMode = [Drawing2D.SmoothingMode]::AntiAlias
            $pen.StartCap = $pen.EndCap = [Drawing2D.LineCap]::Round
            $pen.LineJoin = [Drawing2D.LineJoin]::Round
            $graphics.FillEllipse($brush,1,1,190,190)
            $graphics.DrawLines($pen,[Point[]]@([Point]::new(52,98),[Point]::new(82,128),[Point]::new(141,66)))
            $bitmap.Save((Join-Path $Directory $name),[Imaging.ImageFormat]::Png)
        } finally {
            foreach ($item in @($pen,$brush,$graphics,$bitmap)) { $item.Dispose() }
        }
    }
}
