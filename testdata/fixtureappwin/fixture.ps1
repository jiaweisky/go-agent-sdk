param(
    [switch]$Captcha,
    [switch]$IconCaptcha,
    [switch]$SameTitle,
    [string]$Title = 'Computer Fixture'
)

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

Add-Type @"
using System;
using System.Runtime.InteropServices;

public static class FixtureDpi {
    [DllImport("user32.dll")]
    public static extern bool SetProcessDPIAware();
}
"@

[FixtureDpi]::SetProcessDPIAware() | Out-Null

[System.Windows.Forms.Application]::EnableVisualStyles()

$statePath = $env:FIXTURE_STATE

function Record([string]$key) {
    if ([string]::IsNullOrEmpty($statePath)) {
        return
    }

    Add-Content -LiteralPath $statePath -Value $key
}

function New-Label([string]$text, [int]$x, [int]$y, [int]$w, [int]$h, [int]$size, $color) {
    $label = New-Object System.Windows.Forms.Label
    $label.Text = $text
    $label.Location = New-Object System.Drawing.Point($x, $y)
    $label.Size = New-Object System.Drawing.Size($w, $h)
    $label.Font = New-Object System.Drawing.Font('Segoe UI', $size, [System.Drawing.FontStyle]::Regular)
    if ($null -ne $color) {
        $label.ForeColor = $color
    }

    return $label
}

function Enable-DoubleBuffering($control) {
    $flags = [System.Reflection.BindingFlags]::Instance -bor [System.Reflection.BindingFlags]::NonPublic
    $property = $control.GetType().GetProperty('DoubleBuffered', $flags)
    if ($null -ne $property) {
        $property.SetValue($control, $true, $null)
    }
}

$main = New-Object System.Windows.Forms.Form
$main.Text = $Title
$main.ClientSize = New-Object System.Drawing.Size(480, 320)
$main.StartPosition = 'CenterScreen'
$main.FormBorderStyle = [System.Windows.Forms.FormBorderStyle]::FixedSingle
$main.MaximizeBox = $false
$main.Add_MouseClick({ Record 'main-click' })

$name = New-Object System.Windows.Forms.TextBox
$name.Name = 'nameField'
$name.AccessibleName = 'Name'
$name.Location = New-Object System.Drawing.Point(20, 20)
$name.Size = New-Object System.Drawing.Size(240, 24)
$main.Controls.Add($name)

$save = New-Object System.Windows.Forms.Button
$save.Name = 'saveButton'
$save.AccessibleName = 'Save'
$save.Text = 'Save'
$save.Location = New-Object System.Drawing.Point(20, 60)
$save.Size = New-Object System.Drawing.Size(110, 34)
$save.Font = New-Object System.Drawing.Font('Segoe UI', 12, [System.Drawing.FontStyle]::Regular)
$save.Add_Click({ Record 'save' })
$main.Controls.Add($save)

$danger = New-Object System.Windows.Forms.Button
$danger.Name = 'dangerButton'
$danger.AccessibleName = 'Delete'
$danger.Text = 'Delete'
$danger.Location = New-Object System.Drawing.Point(145, 60)
$danger.Size = New-Object System.Drawing.Size(120, 34)
$danger.Add_Click({ Record 'danger' })
$main.Controls.Add($danger)

$right = New-Object System.Windows.Forms.Button
$right.Name = 'rightClickButton'
$right.AccessibleName = 'Right Click'
$right.Text = 'Right Click'
$right.Location = New-Object System.Drawing.Point(280, 20)
$right.Size = New-Object System.Drawing.Size(140, 32)
$right.Add_MouseDown({
    param($sender, $event)

    if ($event.Button -eq [System.Windows.Forms.MouseButtons]::Right) {
        Record 'right'
    }
})
$main.Controls.Add($right)

$captchaButton = New-Object System.Windows.Forms.Button
$captchaButton.Name = 'captchaButton'
$captchaButton.AccessibleName = 'Captcha'
$captchaButton.Text = 'Captcha'
$captchaButton.Location = New-Object System.Drawing.Point(280, 60)
$captchaButton.Size = New-Object System.Drawing.Size(120, 34)
$main.Controls.Add($captchaButton)

$canvas = New-Object System.Windows.Forms.Panel
$canvas.Name = 'canvas'
$canvas.AccessibleName = 'Canvas'
$canvas.AccessibleRole = [System.Windows.Forms.AccessibleRole]::Grouping
$canvas.BackColor = [System.Drawing.Color]::FromArgb(40, 100, 220)
$canvas.Location = New-Object System.Drawing.Point(20, 160)
$canvas.Size = New-Object System.Drawing.Size(440, 140)
$main.Controls.Add($canvas)

# Slider captcha -------------------------------------------------------------

$pieceSize = 44
$pieceStart = 24
$thumbSize = 48

$script:thumbX = 0
$script:pieceX = $pieceStart
$script:gapX = 0
$script:dragging = $false
$script:startMouseX = 0
$script:startThumbX = 0

$slider = New-Object System.Windows.Forms.Form
$slider.Text = '请完成拼图验证'
if ($SameTitle) {
    $slider.Text = $Title
}
$slider.ClientSize = New-Object System.Drawing.Size(420, 320)
$slider.StartPosition = [System.Windows.Forms.FormStartPosition]::CenterScreen
$slider.FormBorderStyle = [System.Windows.Forms.FormBorderStyle]::FixedSingle
$slider.MaximizeBox = $false
$slider.ShowInTaskbar = $false

$sliderTitle = New-Label '请完成拼图验证' 30 15 300 24 11 ([System.Drawing.Color]::Black)
$sliderTitle.Font = New-Object System.Drawing.Font('Segoe UI', 12, [System.Drawing.FontStyle]::Bold)
$slider.Controls.Add($sliderTitle)

$photo = New-Object System.Windows.Forms.Panel
$photo.Name = 'puzzlePhoto'
$photo.AccessibleName = 'Puzzle Photo'
$photo.AccessibleRole = [System.Windows.Forms.AccessibleRole]::Grouping
$photo.Location = New-Object System.Drawing.Point(30, 60)
$photo.Size = New-Object System.Drawing.Size(360, 180)
$slider.Controls.Add($photo)
Enable-DoubleBuffering $photo

$track = New-Object System.Windows.Forms.Panel
$track.Name = 'sliderTrack'
$track.AccessibleName = 'Slider Track'
$track.AccessibleRole = [System.Windows.Forms.AccessibleRole]::Grouping
$track.Location = New-Object System.Drawing.Point(30, 250)
$track.Size = New-Object System.Drawing.Size(360, 26)
$slider.Controls.Add($track)
Enable-DoubleBuffering $track

$sliderMessage = New-Label '验证拒绝 (-1204)' 30 288 360 22 10 ([System.Drawing.Color]::FromArgb(200, 30, 30))
$sliderMessage.TextAlign = [System.Drawing.ContentAlignment]::MiddleCenter
$sliderMessage.Visible = $false
$slider.Controls.Add($sliderMessage)

function New-PlanePath([double]$x, [double]$y, [double]$w, [double]$h) {
    $path = New-Object System.Drawing.Drawing2D.GraphicsPath
    $points = @(
        [System.Drawing.PointF]::new([single]($x + $w * 0.00), [single]($y + $h * 0.45)),
        [System.Drawing.PointF]::new([single]($x + $w * 0.55), [single]($y + $h * 0.78)),
        [System.Drawing.PointF]::new([single]($x + $w * 1.00), [single]($y + $h * 0.55)),
        [System.Drawing.PointF]::new([single]($x + $w * 0.72), [single]($y + $h * 0.34)),
        [System.Drawing.PointF]::new([single]($x + $w * 0.58), [single]($y + $h * 0.00)),
        [System.Drawing.PointF]::new([single]($x + $w * 0.35), [single]($y + $h * 0.18)),
        [System.Drawing.PointF]::new([single]($x + $w * 0.18), [single]($y + $h * 0.32))
    )
    $path.AddPolygon($points)

    return $path
}

$script:photoBackground = $null

function New-PhotoBackground([int]$width, [int]$height) {
    $bmp = New-Object System.Drawing.Bitmap($width, $height)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $rect = New-Object System.Drawing.Rectangle(0, 0, $width, $height)

    $brush = New-Object System.Drawing.Drawing2D.LinearGradientBrush(
        $rect,
        [System.Drawing.Color]::FromArgb(242, 148, 38),
        [System.Drawing.Color]::FromArgb(26, 89, 199),
        35.0)
    $g.FillRectangle($brush, $rect)
    $brush.Dispose()

    for ($i = 0; $i -lt 14; $i++) {
        $x = ($i * 73) % [Math]::Max(1, $width)
        $y = ($i * 41) % [Math]::Max(1, $height)
        $color = [System.Drawing.Color]::FromArgb(170, (($i * 37) % 200), (($i * 67 + 40) % 200), (($i * 91 + 80) % 200))
        $b = New-Object System.Drawing.SolidBrush($color)
        $g.FillEllipse($b, $x, $y, 70, 50)
        $b.Dispose()
    }

    $g.Dispose()

    return $bmp
}

$photo.Add_Paint({
    param($sender, $event)

    $g = $event.Graphics
    $rect = $sender.ClientRectangle

    if ($null -eq $script:photoBackground -or
        $script:photoBackground.Width -ne $rect.Width -or
        $script:photoBackground.Height -ne $rect.Height) {
        if ($null -ne $script:photoBackground) {
            $script:photoBackground.Dispose()
        }
        $script:photoBackground = New-PhotoBackground $rect.Width $rect.Height
    }

    $g.DrawImageUnscaled($script:photoBackground, 0, 0)

    $pieceY = ($rect.Height - $pieceSize) / 2
    $white = [System.Drawing.Brushes]::White

    $ghost = New-PlanePath $script:gapX $pieceY $pieceSize $pieceSize
    $g.FillPath($white, $ghost)
    $ghost.Dispose()

    $piece = New-PlanePath $script:pieceX $pieceY $pieceSize $pieceSize
    $g.FillPath($white, $piece)
    $g.DrawPath([System.Drawing.Pens]::White, $piece)
    $piece.Dispose()
})

$track.Add_Paint({
    param($sender, $event)

    $g = $event.Graphics
    $rect = $sender.ClientRectangle
    $neutral = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(240, 240, 240))
    $g.FillRectangle($neutral, $rect)
    $neutral.Dispose()

    $blue = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(46, 128, 242))
    $g.FillRectangle($blue, [int]$script:thumbX, 0, $thumbSize, $rect.Height)
    $blue.Dispose()

    $pen = New-Object System.Drawing.Pen([System.Drawing.Color]::White, 1.5)
    $cx = [int]$script:thumbX + $thumbSize / 2
    $cy = $rect.Height / 2
    $g.DrawLines($pen, @(
        [System.Drawing.PointF]::new([single]($cx - 8), [single]($cy - 5)),
        [System.Drawing.PointF]::new([single]($cx - 3), [single]($cy)),
        [System.Drawing.PointF]::new([single]($cx - 8), [single]($cy + 5))
    ))
    $pen.Dispose()
})

$sliderReset = New-Object System.Windows.Forms.Timer
$sliderReset.Interval = 2000
$sliderReset.Add_Tick({
    $sliderReset.Stop()
    $script:thumbX = 0
    $script:pieceX = $pieceStart
    $maxGap = $photo.ClientSize.Width - $pieceSize - 24
    $script:gapX = $maxGap * 0.72
    $sliderMessage.Visible = $false
    $track.Invalidate()
    $photo.Invalidate()
})

function Reset-Slider {
    $sliderReset.Stop()
    $script:thumbX = 0
    $script:pieceX = $pieceStart
    $maxGap = $photo.ClientSize.Width - $pieceSize - 24
    $script:gapX = $maxGap * 0.72
    $sliderMessage.Visible = $false
    $track.Invalidate()
    $photo.Invalidate()
}

$track.Add_MouseDown({
    param($sender, $event)

    Record 'slider-track'

    if ($event.X -lt $script:thumbX -or $event.X -gt $script:thumbX + $thumbSize) {
        return
    }

    $script:dragging = $true
    $script:startMouseX = $event.X
    $script:startThumbX = $script:thumbX
    $sender.Capture = $true
})

$track.Add_MouseMove({
    param($sender, $event)

    if (-not $script:dragging) {
        return
    }

    $travel = $sender.ClientSize.Width - $thumbSize
    $maxX = $travel
    $next = $script:startThumbX + ($event.X - $script:startMouseX)
    if ($next -lt 0) { $next = 0 }
    if ($next -gt $maxX) { $next = $maxX }
    $script:thumbX = $next

    $pieceTravel = $photo.ClientSize.Width - $pieceSize
    if ($travel -gt 0) {
        $script:pieceX = $pieceStart + ($script:thumbX / $travel) * $pieceTravel
    }

    $sender.Invalidate()
    $photo.Invalidate()
})

$track.Add_MouseUp({
    param($sender, $event)

    if (-not $script:dragging) {
        return
    }

    $script:dragging = $false
    $sender.Capture = $false

    Record ("slider-up:{0}:{1}:{2}" -f [int]$script:pieceX, [int]$script:gapX, [int]$script:thumbX)

    if ([Math]::Abs($script:pieceX - $script:gapX) -le 12) {
        $slider.Hide()
        return
    }

    $sliderMessage.Visible = $true
    $sliderReset.Start()
})

$captchaButton.Add_Click({
    Reset-Slider
    $slider.Show()
    $slider.Activate()
})

Reset-Slider

# Icon captcha ---------------------------------------------------------------

$script:iconSelected = New-Object System.Collections.ArrayList

$iconForm = New-Object System.Windows.Forms.Form
$iconForm.Text = '示例应用'
$iconForm.ClientSize = New-Object System.Drawing.Size(520, 432)
$iconForm.StartPosition = [System.Windows.Forms.FormStartPosition]::CenterScreen
$iconForm.FormBorderStyle = [System.Windows.Forms.FormBorderStyle]::FixedSingle
$iconForm.MaximizeBox = $false
$iconForm.ShowInTaskbar = $false

$iconTitle = New-Label '再次点击图标可取消重选' 30 15 300 24 11 ([System.Drawing.Color]::Black)
$iconTitle.Font = New-Object System.Drawing.Font('Segoe UI', 12, [System.Drawing.FontStyle]::Bold)
$iconForm.Controls.Add($iconTitle)

$sequence = New-Object System.Windows.Forms.Panel
$sequence.Name = 'iconSequence'
$sequence.AccessibleName = 'Icon Sequence'
$sequence.AccessibleRole = [System.Windows.Forms.AccessibleRole]::Grouping
$sequence.Location = New-Object System.Drawing.Point(30, 55)
$sequence.Size = New-Object System.Drawing.Size(140, 32)
$iconForm.Controls.Add($sequence)
Enable-DoubleBuffering $sequence

$puzzle = New-Object System.Windows.Forms.Panel
$puzzle.Name = 'puzzleIcons'
$puzzle.AccessibleName = 'Puzzle Icons'
$puzzle.AccessibleRole = [System.Windows.Forms.AccessibleRole]::Grouping
$puzzle.Location = New-Object System.Drawing.Point(30, 90)
$puzzle.Size = New-Object System.Drawing.Size(460, 220)
$iconForm.Controls.Add($puzzle)
Enable-DoubleBuffering $puzzle

$iconFormMessage = New-Label '验证失败' 30 318 460 24 11 ([System.Drawing.Color]::FromArgb(200, 30, 30))
$iconFormMessage.TextAlign = [System.Drawing.ContentAlignment]::MiddleCenter
$iconFormMessage.Visible = $false
$iconForm.Controls.Add($iconFormMessage)

$confirm = New-Object System.Windows.Forms.Button
$confirm.Name = 'confirmIcons'
$confirm.AccessibleName = '确认'
$confirm.Text = '确认'
$confirm.Location = New-Object System.Drawing.Point(30, 350)
$confirm.Size = New-Object System.Drawing.Size(460, 40)
$iconForm.Controls.Add($confirm)

$script:iconItems = @(
    @{ Index = 0; X = 30;  Y = 150; W = 56; H = 56 },
    @{ Index = 1; X = 130; Y = 150; W = 56; H = 56 },
    @{ Index = 2; X = 330; Y = 150; W = 56; H = 56 },
    @{ Index = 3; X = 60;  Y = 50;  W = 56; H = 56 },
    @{ Index = 4; X = 210; Y = 50;  W = 56; H = 56 },
    @{ Index = 5; X = 380; Y = 50;  W = 56; H = 56 }
)

function Draw-Glyph($g, [int]$index, [System.Drawing.RectangleF]$rect, $brush) {
    $cx = $rect.X + $rect.Width / 2
    $cy = $rect.Y + $rect.Height / 2
    $r = [Math]::Min($rect.Width, $rect.Height) / 2

    switch ($index) {
        0 {
            $points = @(
                [System.Drawing.PointF]::new([single]$cx, [single]($cy - $r)),
                [System.Drawing.PointF]::new([single]($cx + $r), [single]($cy + $r)),
                [System.Drawing.PointF]::new([single]($cx - $r), [single]($cy + $r))
            )
            $g.FillPolygon($brush, $points)
        }
        1 {
            $g.FillEllipse($brush, [single]($cx - $r), [single]($cy - $r), [single]($r * 2), [single]($r * 2))
        }
        2 {
            $g.FillRectangle($brush, [single]($cx - $r), [single]($cy - $r), [single]($r * 2), [single]($r * 2))
        }
        3 {
            $points = @(
                [System.Drawing.PointF]::new([single]$cx, [single]($cy - $r)),
                [System.Drawing.PointF]::new([single]($cx + $r), [single]$cy),
                [System.Drawing.PointF]::new([single]$cx, [single]($cy + $r)),
                [System.Drawing.PointF]::new([single]($cx - $r), [single]$cy)
            )
            $g.FillPolygon($brush, $points)
        }
        4 {
            $g.FillRectangle($brush, [single]($cx - $r), [single]($cy - $r / 3), [single]($r * 2), [single]($r * 2 / 3))
            $g.FillRectangle($brush, [single]($cx - $r / 3), [single]($cy - $r), [single]($r * 2 / 3), [single]($r * 2))
        }
        default {
            $points = New-Object System.Drawing.PointF[] 10
            for ($i = 0; $i -lt 10; $i++) {
                $angle = -[Math]::PI / 2 + $i * [Math]::PI / 5
                $radius = if ($i % 2 -eq 0) { $r } else { $r * 0.45 }
                $points[$i] = [System.Drawing.PointF]::new(
                    [single]($cx + [Math]::Cos($angle) * $radius),
                    [single]($cy + [Math]::Sin($angle) * $radius))
            }
            $g.FillPolygon($brush, $points)
        }
    }
}

function Draw-Badge($g, [int]$position, [System.Drawing.RectangleF]$rect) {
    $x = $rect.X + $rect.Width + 8
    $y = $rect.Y + $rect.Height / 2

    $green = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(46, 190, 90))
    $g.FillEllipse($green, [single]($x - 15), [single]($y - 15), 30, 30)
    $green.Dispose()

    $ring = New-Object System.Drawing.Pen([System.Drawing.Color]::White, 2)
    $g.DrawEllipse($ring, [single]($x - 13.5), [single]($y - 13.5), 27, 27)
    $ring.Dispose()

    $text = [string]($position + 1)
    $font = New-Object System.Drawing.Font('Segoe UI', 10, [System.Drawing.FontStyle]::Bold)
    $size = $g.MeasureString($text, $font)
    $g.DrawString($text, $font, [System.Drawing.Brushes]::White,
        [single]($x - $size.Width / 2), [single]($y - $size.Height / 2))
    $font.Dispose()
}

$sequence.Add_Paint({
    param($sender, $event)

    $g = $event.Graphics
    $g.Clear([System.Drawing.Color]::FromArgb(240, 240, 240))
    $brush = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(30, 40, 60))
    $order = @(5, 1, 4)
    for ($i = 0; $i -lt $order.Count; $i++) {
        $rect = New-Object System.Drawing.RectangleF(($i * 40 + 2), 2, 28, 28)
        Draw-Glyph $g $order[$i] $rect $brush
    }
    $brush.Dispose()
})

$puzzle.Add_Paint({
    param($sender, $event)

    $g = $event.Graphics
    $rect = $sender.ClientRectangle
    $brush = New-Object System.Drawing.Drawing2D.LinearGradientBrush(
        $rect,
        [System.Drawing.Color]::FromArgb(51, 115, 204),
        [System.Drawing.Color]::FromArgb(217, 166, 64),
        20.0)
    $g.FillRectangle($brush, $rect)
    $brush.Dispose()

    $dark = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(30, 40, 60))
    $halo = [System.Drawing.Brushes]::White

    foreach ($item in $script:iconItems) {
        $g.FillEllipse($halo, $item.X - 8, $item.Y - 8, $item.W + 16, $item.H + 16)
        $r = New-Object System.Drawing.RectangleF($item.X, $item.Y, $item.W, $item.H)
        Draw-Glyph $g $item.Index $r $dark
        $r = New-Object System.Drawing.RectangleF($item.X, $item.Y, $item.W, $item.H)
        $position = $script:iconSelected.IndexOf($item.Index)
        if ($position -ge 0) {
            Draw-Badge $g $position $r
        }
    }

    $dark.Dispose()
})

$iconReset = New-Object System.Windows.Forms.Timer
$iconReset.Interval = 1200
$iconReset.Add_Tick({
    $iconReset.Stop()
    $iconFormMessage.Visible = $false
})

$puzzle.Add_MouseDown({
    param($sender, $event)

    foreach ($item in $script:iconItems) {
        if ($event.X -lt $item.X - 8 -or $event.X -gt $item.X + $item.W + 8) { continue }
        if ($event.Y -lt $item.Y - 8 -or $event.Y -gt $item.Y + $item.H + 8) { continue }

        if ($script:iconSelected.Contains($item.Index)) {
            $script:iconSelected.Remove($item.Index)
        } else {
            $script:iconSelected.Add($item.Index) | Out-Null
        }

        $sender.Invalidate()
        return
    }
})

$confirm.Add_Click({
    if (($script:iconSelected -join ',') -eq '5,1,4') {
        $iconForm.Hide()
        return
    }

    $iconFormMessage.Visible = $true
    $iconReset.Start()
    $script:iconSelected.Clear()
    $puzzle.Invalidate()
})

$main.Add_Shown({
    if ($Captcha) {
        $script:startupCaptchaTimer = New-Object System.Windows.Forms.Timer
        $script:startupCaptchaTimer.Interval = 200
        $script:startupCaptchaTimer.Add_Tick({
            param($sender, $event)

            $sender.Stop()
            Reset-Slider
            $slider.Show()
            $slider.Activate()
        })
        $script:startupCaptchaTimer.Start()
    }

    if ($IconCaptcha) {
        $script:startupIconTimer = New-Object System.Windows.Forms.Timer
        $script:startupIconTimer.Interval = 200
        $script:startupIconTimer.Add_Tick({
            param($sender, $event)

            $sender.Stop()
            $iconForm.Show()
            $iconForm.Activate()
        })
        $script:startupIconTimer.Start()
    }
})

[System.Windows.Forms.Application]::Run($main)
