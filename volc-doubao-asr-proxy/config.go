package main

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config proxy 本地配置（对应 config.yaml）。
type Config struct {
	Listen       string      `yaml:"listen"`        // proxy 监听地址（Higress / 客户端连这里）
	UpstreamBase string      `yaml:"upstream_base"` // 上游(火山) WebSocket base；路径由 SDK 请求 path 冡定
	PubkeyPath   string      `yaml:"pubkey_path"`   // 服务端 RSA 公钥 PEM（跳过 RA，本地加载）
	APIKey       string      `yaml:"api_key"`       // 火山 api_key（固定在 proxy，不下发 SDK）
	Endpoint     string      `yaml:"endpoint"`      // 火山 endpoint（兼作 X-Api-Resource-Id，固定在 proxy）
	Kafka        KafkaConfig `yaml:"kafka"`         // 用量上报 Kafka（不配则只打日志）
}

// KafkaConfig 用量上报 Kafka 集群配置。
type KafkaConfig struct {
	Brokers []string `yaml:"brokers"` // broker 地址列表（集群）
	Topic   string   `yaml:"topic"`   // 上报 topic
}

// LoadConfig 从 YAML 文件读取并校验配置。
func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读配置 %s: %w", path, err)
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("解析配置 %s: %w", path, err)
	}
	if c.Listen == "" {
		c.Listen = ":18080"
	}
	if c.UpstreamBase == "" {
		return nil, fmt.Errorf("配置缺少 upstream_base")
	}
	if c.PubkeyPath == "" {
		return nil, fmt.Errorf("配置缺少 pubkey_path")
	}
	if c.APIKey == "" {
		return nil, fmt.Errorf("配置缺少 api_key")
	}
	if c.Endpoint == "" {
		return nil, fmt.Errorf("配置缺少 endpoint")
	}
	return &c, nil
}
