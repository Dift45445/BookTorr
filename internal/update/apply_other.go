//go:build !linux && !windows

package update

import "errors"

func applyDownloaded(string) error {
	return errors.New("автоматическая установка обновления не поддерживается на этой платформе")
}
