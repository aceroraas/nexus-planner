package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Design tokens of the official web UI (web/src/styles.css). The desktop
// mirrors them so both clients share one identity: near-black background,
// deep panels, lime accent and cyan links.
var (
	colorBG       = s.Hex("#0a0c0f")
	colorBGSoft   = s.Hex("#0e1116")
	colorPanel    = s.Hex("#11151b")
	colorPanel2   = s.Hex("#151a21")
	colorLine     = s.Hex("#232a34")
	colorLineSoft = s.Hex("#1a2028")
	colorText     = s.Hex("#e9eef5")
	colorMuted    = s.Hex("#8b97a8")
	colorFaint    = s.Hex("#7e8a9a")
	colorAccent   = s.Hex("#c6f36b")
	colorAccent2  = s.Hex("#79e6ff")
	colorOK       = s.Hex("#68d391")
	colorWarn     = s.Hex("#ffc857")
	colorDanger   = s.Hex("#ff6e6e")
	colorViolet   = s.Hex("#b69cff")
)

// nexusTheme is the web palette as a Mygo window theme, so built-in
// controls (buttons, inputs, scrollbars, the command palette) match it.
func nexusTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Background = colorBG
	t.Surface = colorPanel
	t.SurfaceHover = colorPanel2
	t.SurfacePressed = colorLine
	t.Border = colorLine
	t.BorderStrong = s.Hex("#303947")
	t.Text = colorText
	t.TextMuted = colorMuted
	t.Accent = colorAccent
	t.AccentHover = s.Hex("#d3ff80")
	t.AccentPressed = s.Hex("#9ee24d")
	t.AccentText = colorBG
	t.Selection = colorAccent.Alpha(0.35)
	t.Focus = colorAccent2.Alpha(0.65)
	t.Danger = colorDanger
	t.Warning = colorWarn
	t.Success = colorOK
	t.Inverse = colorText
	t.InverseText = colorBG
	t.Scrollbar = s.Hex("#2a3340")
	t.ScrollbarWidth = 8
	t.Radius = 10
	t.Spacing = 4
	t.FontSize = 14
	return t
}

// Layout and type scale. The web uses 264px sidebar, 34/54px page padding,
// 14px radius panels, 38px page titles and 10px uppercase eyebrows.
var (
	shellStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(colorBG))
	sideStyle  = s.Of(s.Width(264), s.Height(s.Fill), s.Padding(20, 16), s.Gap(18), s.Background(colorBGSoft))
	sideLine   = s.Of(s.Width(1), s.Height(s.Fill), s.Background(colorLineSoft))
	mainScroll = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	mainInner  = s.Of(s.Width(s.Fill), s.Padding(34, 54, 80, 54), s.Gap(22))

	brandName  = s.Of(s.FontSize(16), s.FontWeight(s.Bold), s.LetterSpacing(-0.3))
	brandSmall = s.Of(s.FontSize(10), s.LetterSpacing(1.4), s.TextColor(colorFaint))

	eyebrowStyle = s.Of(s.FontSize(10), s.FontWeight(s.Medium), s.LetterSpacing(1.4), s.TextColor(colorFaint))
	pageTitle    = s.Of(s.FontSize(34), s.FontWeight(s.Bold), s.LetterSpacing(-1), s.LineHeight(1.1))
	pageSubtitle = s.Of(s.FontSize(14), s.TextColor(colorMuted), s.LineHeight(1.5), s.MaxLines(2))
	sectionTitle = s.Of(s.FontSize(18), s.FontWeight(s.Bold), s.LetterSpacing(-0.3))
	sectionSub   = s.Of(s.FontSize(13), s.TextColor(colorMuted), s.LineHeight(1.5), s.MaxLines(2))
	bodyText     = s.Of(s.FontSize(14), s.LineHeight(1.5))
	strongText   = s.Of(s.FontSize(15), s.FontWeight(s.Bold), s.LineHeight(1.35))
	mutedText    = s.Of(s.FontSize(13), s.TextColor(colorMuted), s.LineHeight(1.5))
	smallText    = s.Of(s.FontSize(12), s.TextColor(colorFaint), s.LineHeight(1.45))
	monoText     = s.Of(s.FontSize(11), s.TextColor(colorFaint), s.LineHeight(1.4), s.MaxLines(2))

	panelStyle = s.Of(s.Padding(18), s.Gap(14), s.Radius(14), s.BorderWidth(1), s.BorderColor(colorLine), s.Background(colorPanel))
	cardStyle  = s.Of(s.Padding(18), s.Gap(8), s.Radius(14), s.BorderWidth(1), s.BorderColor(colorLine), s.Background(colorPanel),
		s.Hover(s.Background(colorPanel2), s.BorderColor(s.Hex("#303947"))))
	insetStyle = s.Of(s.Padding(12), s.Gap(6), s.Radius(10), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Background(colorBGSoft))

	navIdle = s.Of(s.PaddingY(8), s.PaddingX(10), s.Gap(10), s.Radius(10), s.Align(s.Center), s.Background(s.Transparent),
		s.Hover(s.Background(colorPanel)))
	navActive = s.Of(s.PaddingY(8), s.PaddingX(10), s.Gap(10), s.Radius(10), s.Align(s.Center),
		s.Background(colorPanel), s.BorderWidth(1), s.BorderColor(colorLine))
	navLabelIdle   = s.Of(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colorMuted))
	navLabelActive = s.Of(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colorText))

	buttonGhost = s.Of(s.Background(s.Transparent), s.BorderColor(s.Transparent), s.TextColor(colorMuted),
		s.Hover(s.Background(colorPanel2), s.BorderColor(colorLine), s.TextColor(colorText)))
	buttonDangerStyle = s.Of(s.Background(s.Transparent), s.BorderColor(s.Transparent), s.TextColor(colorDanger),
		s.Hover(s.Background(colorDanger.Alpha(0.12)), s.BorderColor(colorDanger.Alpha(0.35))))
	buttonSmall       = s.Of(s.PaddingY(6), s.PaddingX(10), s.FontSize(12), s.Radius(8))
	buttonAccentGhost = s.Of(s.Background(s.Transparent), s.BorderColor(s.Transparent), s.TextColor(colorAccent),
		s.Hover(s.Background(colorAccent.Alpha(0.1)), s.BorderColor(colorAccent.Alpha(0.3))))
	buttonChip = s.Of(s.PaddingY(6), s.PaddingX(10), s.FontSize(12), s.Radius(8),
		s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(colorLine), s.TextColor(colorMuted),
		s.Hover(s.Background(colorPanel2), s.BorderColor(s.Hex("#303947")), s.TextColor(colorText)))
	iconButton = s.Of(s.Width(30), s.Height(30), s.Radius(8), s.Align(s.Center), s.Justify(s.Center),
		s.Background(s.Transparent), s.Hover(s.Background(colorPanel2), s.BorderWidth(1), s.BorderColor(colorLine)))
)

var (
	brandMark = s.Of(s.Width(38), s.Height(38), s.Radius(12), s.Background(colorAccent), s.Align(s.Center), s.Justify(s.Center))
	divider   = s.Of(s.Width(s.Fill), s.Height(1), s.Background(colorLineSoft))
	cardHalf  = s.Of(s.Width(s.Percent(48)))
	cardFull  = s.Of(s.Width(s.Fill))
)
