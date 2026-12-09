/*
 * Copyright 2025 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package conf

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/RanFeng/ilog"
	"gopkg.in/yaml.v3"
)

// DeerConfig parses conf/deer-go.yaml.
type DeerConfig struct {
	MCP struct {
		Servers map[string]MCPServerConfig `yaml:"servers"`
	} `yaml:"mcp"`
	Model struct {
		DefaultModel string `yaml:"default_model"`
		APIKey       string `yaml:"api_key"`
		BaseURL      string `yaml:"base_url"`
		// UseJSONSchema enables OpenAI-style JSON schema for Planner.
		// Keep false for local Ollama; many local backends reject json_schema.
		UseJSONSchema bool `yaml:"use_json_schema"`
	} `yaml:"model"`
	Setting struct {
		MaxPlanIterations int    `yaml:"max_plan_iterations"`
		MaxStepNum        int    `yaml:"max_step_num"`
		CheckpointPath    string `yaml:"checkpoint_path"`
	} `yaml:"setting"`
}

// MCPServerConfig supports stdio (command/args/env) and SSE (url/headers).
type MCPServerConfig struct {
	Command string            `yaml:"command,omitempty"`
	Args    []string          `yaml:"args,omitempty"`
	Env     map[string]string `yaml:"env,omitempty"`
	URL     string            `yaml:"url,omitempty"`
	Headers []string          `yaml:"headers,omitempty"`
}

var Config *DeerConfig = &DeerConfig{}

func LoadDeerConfig(ctx context.Context) {
	dir, err := os.Getwd()
	if err != nil {
		panic(fmt.Sprintf("get working directory failed: %v", err))
	}

	configPath := os.Getenv("DEER_GO_CONFIG")
	if configPath == "" {
		configPath = filepath.Join(dir, "conf", "deer-go.yaml")
	}

	configData, err := os.ReadFile(configPath)
	if err != nil {
		panic(fmt.Sprintf("read config %s failed: %v", configPath, err))
	}

	expanded := os.ExpandEnv(string(configData))

	var deerConfig DeerConfig
	if err := yaml.Unmarshal([]byte(expanded), &deerConfig); err != nil {
		panic(fmt.Sprintf("parse config %s failed: %v", configPath, err))
	}

	applyEnvOverrides(&deerConfig)
	ilog.EventInfo(ctx, "load_config", "conf", deerConfig, "path", configPath)
	Config = &deerConfig
}

func applyEnvOverrides(cfg *DeerConfig) {
	if v := os.Getenv("MODEL_BASE_URL"); v != "" {
		cfg.Model.BaseURL = v
	}
	if v := os.Getenv("MODEL_API_KEY"); v != "" {
		cfg.Model.APIKey = v
	}
	if v := os.Getenv("MODEL_NAME"); v != "" {
		cfg.Model.DefaultModel = v
	}
	if v := os.Getenv("MODEL_USE_JSON_SCHEMA"); v != "" {
		cfg.Model.UseJSONSchema = parseBool(v)
	}
	if v := os.Getenv("MAX_PLAN_ITERATIONS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Setting.MaxPlanIterations = n
		}
	}
	if v := os.Getenv("MAX_STEP_NUM"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Setting.MaxStepNum = n
		}
	}
	if v := os.Getenv("CHECKPOINT_PATH"); v != "" {
		cfg.Setting.CheckpointPath = v
	}
	if cfg.Setting.CheckpointPath == "" {
		cfg.Setting.CheckpointPath = "data/checkpoints.db"
	}
	// NewDeerCheckPoint reads CHECKPOINT_PATH; keep env in sync with yaml.
	if os.Getenv("CHECKPOINT_PATH") == "" {
		_ = os.Setenv("CHECKPOINT_PATH", cfg.Setting.CheckpointPath)
	}
}

func parseBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
