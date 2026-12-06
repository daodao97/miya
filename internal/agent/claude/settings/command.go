package settings

import "miya/internal/prefs"

func SaveCommand(command string) { prefs.Save("claudeCommand", command) }
