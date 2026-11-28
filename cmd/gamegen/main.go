// gamegen 离线生成策划表类型和版本化数据包。
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"game.local/server/gamedata"
	"game.local/server/internal/configgen"
)

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run 读取表结构与 CSV 或 XLSX，完成校验后写入代码和版本化数据包。
func run(args []string, stderr io.Writer) error {
	flags := flag.NewFlagSet("gamegen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	schemaPath := flags.String("schema", "configs/schema/game.json", "表结构 JSON")
	sourcePath := flags.String("source", "configs/source", "源表目录")
	formatName := flags.String("format", "csv", "源格式：csv 或 xlsx")
	outPath := flags.String("out", "gen/tables", "生成 Go 包目录")
	distPath := flags.String("dist", "configs/dist/game.json", "发布数据包路径")
	check := flags.Bool("check", false, "仅校验生成产物是否与源文件一致")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments")
	}
	f, err := os.Open(*schemaPath)
	if err != nil {
		return err
	}
	raw, err := gamedata.ReadFile(f)
	_ = f.Close()
	if err != nil {
		return err
	}
	schema, err := gamedata.DecodeSchema(raw)
	if err != nil {
		return err
	}
	var code, data []byte
	switch *formatName {
	case "csv":
		code, data, err = configgen.Generate(schema, os.DirFS(*sourcePath))
	case "xlsx":
		code, data, err = configgen.GenerateExcel(schema, *sourcePath)
	default:
		return fmt.Errorf("unsupported source format %q (want csv or xlsx)", *formatName)
	}
	if err != nil {
		return err
	}
	outputs := []struct {
		path string
		data []byte
	}{{filepath.Join(*outPath, "tables_gen.go"), code}, {filepath.Join(*outPath, "data.json"), data}, {*distPath, data}}
	// 完成所有解析和校验后才写输出；单个文件通过 rename 原子替换。
	for _, out := range outputs {
		if *check {
			got, err := os.ReadFile(out.path)
			if err != nil {
				return err
			}
			if !bytes.Equal(got, out.data) {
				return fmt.Errorf("%s is stale; run make generate-config", out.path)
			}
		} else if err := writeAtomic(out.path, out.data); err != nil {
			return err
		}
	}
	return nil
}

// writeAtomic 在目标目录创建临时文件，再用 rename 替换单个输出文件。
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".gamegen-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0644); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
