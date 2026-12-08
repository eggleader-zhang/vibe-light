package providers

type RegionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Metadata struct {
	ID                 string         `json:"id"`
	NameZH             string         `json:"nameZh"`
	NameEN             string         `json:"nameEn"`
	BrandColor         string         `json:"brandColor"`
	AuthModes          []string       `json:"authModes"`
	DefaultAuthMode    string         `json:"defaultAuthMode"`
	DefaultDisplayName string         `json:"defaultDisplayName"`
	SupportsRegion     bool           `json:"supportsRegion"`
	Regions            []RegionOption `json:"regions"`
	DefaultRegion      string         `json:"defaultRegion,omitempty"`
	SupportsOrg        bool           `json:"supportsOrg"`
}

// Catalog 按管理台展示顺序读取已注册的驱动能力。
func Catalog(lookup func(string) Provider) []Metadata {
	presentation := [...]struct {
		id, name, color string
	}{
		{Codex, "OpenAI 编程订阅", "#58D8AE"},
		{Kimi, "Kimi 编程套餐", "#8D9AFF"},
		{OpenCode, "OpenCode Go 编程套餐", "#F3AA77"},
		{Grok, "Grok 订阅", "#CBD3DD"},
		{Ollama, "Ollama 云服务", "#D6C3FF"},
		{DeepSeek, "深度求索 API", "#789CFF"},
	}
	result := make([]Metadata, 0, len(presentation))
	for _, item := range presentation {
		driver := lookup(item.id)
		if driver == nil {
			continue
		}
		desc := driver.Descriptor()
		meta := Metadata{
			ID: desc.ID, NameZH: item.name, NameEN: desc.Name, BrandColor: item.color,
			DefaultDisplayName: desc.Name, DefaultAuthMode: desc.DefaultMode,
			AuthModes: []string{}, Regions: []RegionOption{},
		}
		if _, ok := driver.(DeviceProvider); ok {
			meta.AuthModes = append(meta.AuthModes, OAuthMode)
			_, meta.SupportsOrg = driver.(OrgProvider)
		}
		if desc.Token {
			// API Key 在账号存储中和旧版 Token 使用相同的认证模式。
			mode := "api_key"
			if desc.ID == OpenCode {
				mode = TokenMode
			}
			meta.AuthModes = append(meta.AuthModes, mode)
			if desc.DefaultMode == TokenMode {
				meta.DefaultAuthMode = mode
			}
		}
		if desc.ID == Kimi {
			meta.SupportsRegion = true
			meta.Regions = []RegionOption{{ID: China, Name: "中国区"}, {ID: Global, Name: "国际区"}}
			meta.DefaultRegion, _ = NormalizeRegion("")
		}
		result = append(result, meta)
	}
	return result
}
