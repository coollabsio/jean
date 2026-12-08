package platform

// GetDefaultShell returns wsl.exe in WSL mode, else powershell.exe.
func GetDefaultShell() string {
	if GetWSLConfig().Enabled {
		return "wsl.exe"
	}
	return "powershell.exe"
}
