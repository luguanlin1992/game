package app

import (
	"errors"
	"os"

	generated "example.local/demo/gen/tables"
	"game.local/server/gamedata"
)

// loadGameData 读取有大小上限的配置包；空路径表示使用内嵌默认包。
func loadGameData(path string) ([]byte, error) {
	if path == "" {
		return generated.Default(), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return gamedata.ReadFile(f)
}

// ReloadGameData 从启动时指定的文件重新加载整包，失败保留旧快照。
// 读取与发布串行，避免并发重载旧文件覆盖较新候选；允许显式回滚到旧包。
func (a *App) ReloadGameData() error {
	a.dataMu.Lock()
	defer a.dataMu.Unlock()
	if a.cfg.GameDataFile == "" {
		return errors.New("GAME_DATA_FILE is not configured; embedded data cannot be reloaded")
	}
	data, err := loadGameData(a.cfg.GameDataFile)
	if err != nil {
		return err
	}
	if err := a.tables.Reload(data); err != nil {
		return err
	}
	a.log.Info("策划配置已发布", "config_version", a.tables.Current().Version())
	return nil
}
