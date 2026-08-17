package mediaorganize

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/mediaorganize/tmdb"
)

var tmdbQueryIDRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])tmdb(?:id)?\s*[=:\-_]?\s*(\d{1,10})(?:$|[^0-9])`)

func (s *Service) SearchTMDB(ctx context.Context, query string, year *int, language, mediaType string) ([]json.RawMessage, error) {
	settingsDict := SettingsDict(s.settings)
	apiKey := strings.TrimSpace(stringFromAny(settingsDict["tmdb_api_key"]))
	if apiKey == "" {
		return nil, domain.Errorf(domain.CodeValidation, "未配置 TMDB API Key")
	}
	if language == "" {
		language = stringFromAny(settingsDict["tmdb_language"])
	}
	client := tmdb.NewClient(tmdb.Options{
		APIKey:   apiKey,
		Language: language,
		ProxyURL: buildProxyURL(settingsDict),
	})

	query = strings.TrimSpace(query)
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	if mt == "" {
		mt = "auto"
	}

	if id := parseTMDBQueryID(query); id != "" {
		return lookupTMDBSearchResults(ctx, client, id, mt)
	}

	if mt == "auto" || mt == "both" {
		movies, err := client.Search(ctx, query, year, "movie")
		if err != nil {
			return nil, err
		}
		tvs, err := client.Search(ctx, query, year, "tv")
		if err != nil {
			return nil, err
		}
		out := make([]json.RawMessage, 0, len(movies)+len(tvs))
		out = append(out, injectMediaType(movies, "movie")...)
		out = append(out, injectMediaType(tvs, "tv")...)
		// 直接返回 TMDB 模糊搜索结果；不过滤别名（如 海贼王→航海王），由用户/打分择优。
		return out, nil
	}

	results, err := client.Search(ctx, query, year, mt)
	if err != nil {
		return nil, err
	}
	return injectMediaType(results, mt), nil
}

func parseTMDBQueryID(query string) string {
	q := strings.TrimSpace(query)
	if q == "" {
		return ""
	}
	if n, err := strconv.Atoi(q); err == nil && n > 0 {
		if len(q) == 4 && n >= 1800 && n <= 2099 {
			return ""
		}
		return strconv.Itoa(n)
	}
	if m := tmdbQueryIDRe.FindStringSubmatch(q); len(m) >= 2 {
		if m[1] != "" {
			return m[1]
		}
	}
	return ""
}

func lookupTMDBSearchResults(ctx context.Context, client *tmdb.Client, id, mediaType string) ([]json.RawMessage, error) {
	var types []string
	switch mediaType {
	case "movie":
		types = []string{"movie"}
	case "tv":
		types = []string{"tv"}
	default:
		types = []string{"movie", "tv"}
	}
	out := make([]json.RawMessage, 0, 2)
	var lastErr error
	for _, mt := range types {
		raw, err := client.Lookup(ctx, id, mt)
		if err != nil {
			lastErr = err
			continue
		}
		tagged := injectMediaType([]json.RawMessage{raw}, mt)
		out = append(out, tagged...)
	}
	// 指定类型未命中时，回退尝试另一种类型，避免 media_type 与实际不一致导致 404。
	if len(out) == 0 && len(types) == 1 {
		other := "tv"
		if types[0] == "tv" {
			other = "movie"
		}
		raw, err := client.Lookup(ctx, id, other)
		if err == nil {
			out = append(out, injectMediaType([]json.RawMessage{raw}, other)...)
		} else if lastErr == nil {
			lastErr = err
		}
	}
	if len(out) == 0 {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, domain.Errorf(domain.CodeNotFound, "未找到 TMDB ID %s", id)
	}
	return out, nil
}

// EnrichImagePaths 将搜索结果中的 poster_path / backdrop_path 补全为完整图片 URL，
// 使其尊重 TMDB_API_BASE_URL 代理配置（前端无需再硬编码 image.tmdb.org）。
// 仅用于 API 展示层；内部 lookup 等流程仍使用原始相对路径。
func EnrichImagePaths(results []json.RawMessage, size string) []json.RawMessage {
	if len(results) == 0 {
		return results
	}
	out := make([]json.RawMessage, 0, len(results))
	for _, raw := range results {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			out = append(out, raw)
			continue
		}
		if p := tmdb.ImageBaseURL(size, stringFromAny(m["poster_path"])); p != "" {
			m["poster_path"] = p
		}
		if b := tmdb.ImageBaseURL(size, stringFromAny(m["backdrop_path"])); b != "" {
			m["backdrop_path"] = b
		}
		if n, err := json.Marshal(m); err == nil {
			out = append(out, n)
		} else {
			out = append(out, raw)
		}
	}
	return out
}

func injectMediaType(results []json.RawMessage, mediaType string) []json.RawMessage {
	if len(results) == 0 {
		return results
	}
	out := make([]json.RawMessage, 0, len(results))
	for _, raw := range results {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			out = append(out, raw)
			continue
		}
		m["media_type"] = mediaType
		b, err := json.Marshal(m)
		if err != nil {
			out = append(out, raw)
			continue
		}
		out = append(out, b)
	}
	return out
}
