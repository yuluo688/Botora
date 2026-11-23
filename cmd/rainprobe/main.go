package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"time"

	"bothub/internal/provider"
)

func main() {
	path := flag.String("config", "deploy/rainprobe.example.json", "探针配置路径")
	keyfile := flag.String("key-file", "", "受限权限的 API Key 文本文件；未指定则使用 RAINCPA_API_KEY")
	timeout := flag.Duration("timeout", 90*time.Second, "单次请求超时")
	flag.Parse()
	c, err := load(*path, *keyfile, *timeout)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := provider.Probe(ctx, c); err != nil {
		log.Fatal(err)
	}
	fmt.Println("Responses 探针通过：两轮合成工具调用；第二轮核对了第一轮生成的随机值。")
}

func load(path, keyfile string, timeout time.Duration) (provider.Config, error) {
	var c provider.Config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return c, err
	}
	if d.Decode(new(any)) != io.EOF {
		return c, fmt.Errorf("配置必须是一个 JSON 对象")
	}
	c.APIKey = os.Getenv("RAINCPA_API_KEY")
	if keyfile != "" {
		b, err := os.ReadFile(keyfile)
		if err != nil {
			return c, err
		}
		c.APIKey = strings.TrimSpace(string(b))
		clear(b)
	}
	c.Timeout = timeout
	return c, nil
}
