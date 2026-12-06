package widgets

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"miya/internal/prefs"
	"miya/locales"
)

var ApplyInterfaceLanguage = func(tag string) { mygo.App.SetLocale(tag) }

func ConfigureInterfaceLanguage() {
	if saved := prefs.Load("interfaceLanguage"); saved != "" {
		ApplyInterfaceLanguage(prefs.NormalizeInterfaceLanguage(saved))
	}
}

func SetInterfaceLanguage(tag string) {
	tag = prefs.NormalizeInterfaceLanguage(tag)
	saved := tag
	if saved == "" {
		saved = "system"
	}
	prefs.Save("interfaceLanguage", saved)
	ApplyInterfaceLanguage(tag)
}

func UseInterfaceLanguage(c *ui.Context) {
	locales.SetCurrent(c.Locale())
}

func LanguageSettings(c *ui.Context) {
	SettingRow(c, tr("Interface language"), tr("Changes apply immediately on this device."), func() { languageOptions(c) })
}

func languageOptions(c *ui.Context) {
	saved := prefs.NormalizeInterfaceLanguage(prefs.Load("interfaceLanguage"))
	opts := []Option[string]{
		{Value: "", Label: tr("Follow system")},
		{Value: "zh-Hans", Label: i18n.Autonym("zh-Hans")},
		{Value: "en", Label: i18n.Autonym("en")},
	}
	if next, changed := SegmentedOption(c.Key("interface-language"), saved, opts, func(el ui.Element) { el.Label(tr("Interface language")) }); changed {
		SetInterfaceLanguage(next)
	}
}
