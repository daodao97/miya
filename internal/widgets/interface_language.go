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

func UseInterfaceLanguage() {
	c := ui.Current()
	locales.SetCurrent(c.Locale())
}

func LanguageSettings() {
	SettingRow(tr("Interface language"), tr("Changes apply immediately on this device."), func() { languageOptions() })
}

func languageOptions() {
	saved := prefs.NormalizeInterfaceLanguage(prefs.Load("interfaceLanguage"))
	opts := []Option[string]{
		{Value: "", Label: tr("Follow system")},
		{Value: "zh-Hans", Label: i18n.Autonym("zh-Hans")},
		{Value: "en", Label: i18n.Autonym("en")},
	}
	SegmentedOption("interface-language", saved, opts, func(el ui.Element) { el.Label(tr("Interface language")) }, SetInterfaceLanguage)
}
