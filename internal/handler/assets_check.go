package handler

import "fmt"

// CheckBrowserAssets checks the same filesystem used to serve browser requests.
func CheckBrowserAssets() error {
	file, err := assetFileSystem().Open("/css/output.css")
	if err != nil {
		return fmt.Errorf("dashboard stylesheet unavailable: %w; use task build for a standalone binary, or run task generate and start from the project directory", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("dashboard stylesheet is empty or invalid; run task generate and rebuild")
	}
	return nil
}
