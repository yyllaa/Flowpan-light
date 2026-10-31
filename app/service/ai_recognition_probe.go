package service

import (
	"context"
	"strings"
	"time"
)

const defaultAIRecognitionProbeInput = "西虹市首富"

type AIRecognitionProbeResult struct {
	Input      string                 `json:"input"`
	AI         AIRecognitionProbeAI   `json:"ai"`
	TMDB       AIRecognitionProbeTMDB `json:"tmdb"`
	DurationMS int64                  `json:"duration_ms"`
}

type AIRecognitionProbeAI struct {
	Configured bool             `json:"configured"`
	Reachable  bool             `json:"reachable"`
	LatencyMS  int64            `json:"latency_ms,omitempty"`
	Result     organizeAIResult `json:"result,omitempty"`
	Message    string           `json:"message,omitempty"`
	ErrorType  string           `json:"error_type,omitempty"`
	Provider   string           `json:"provider,omitempty"`
	Model      string           `json:"model,omitempty"`
	Fallback   bool             `json:"fallback,omitempty"`
}

type AIRecognitionProbeTMDB struct {
	Configured bool             `json:"configured"`
	Reachable  bool             `json:"reachable"`
	LatencyMS  int64            `json:"latency_ms"`
	PosterURL  string           `json:"poster_url,omitempty"`
	Result     organizeTMDBInfo `json:"result,omitempty"`
	Message    string           `json:"message,omitempty"`
}

func (f *Flowpan) ProbeAIRecognition(ctx context.Context, input string) AIRecognitionProbeResult {
	input = strings.TrimSpace(input)
	if input == "" {
		input = defaultAIRecognitionProbeInput
	}
	cfg := f.OrganizeConfig()
	aiCfg := f.AIConfig()
	start := time.Now()
	result := AIRecognitionProbeResult{Input: input}

	if len(aiCfg.providers()) == 0 {
		result.AI.Message = "AI 未配置"
		result.AI.ErrorType = aiErrorNotConfigured
	} else {
		result.AI.Configured = true
		aiStart := time.Now()
		aiResult, info, err := runAIRecognitionWithFallback(ctx, aiCfg, input)
		result.AI.LatencyMS = time.Since(aiStart).Milliseconds()
		result.AI.Provider = info.ProviderName
		result.AI.Model = info.Model
		result.AI.Fallback = info.UsedFallback
		if err != nil {
			result.AI.ErrorType, result.AI.Message = friendlyAIError(err)
		} else {
			result.AI.Reachable = true
			result.AI.Result = aiResult
		}
	}

	tmdbClient := newOrganizeTMDBClient(cfg)
	if tmdbClient == nil {
		result.TMDB.Message = "TMDB 未配置"
		result.DurationMS = time.Since(start).Milliseconds()
		return result
	}
	result.TMDB.Configured = true
	tmdbStart := time.Now()
	tmdbInfo, err := tmdbClient.recognize(ctx, aiRecognitionProbeVideo(input, result.AI.Result))
	result.TMDB.LatencyMS = time.Since(tmdbStart).Milliseconds()
	if err != nil {
		result.TMDB.Message = err.Error()
	} else {
		result.TMDB.Reachable = true
		result.TMDB.Result = tmdbInfo
		result.TMDB.PosterURL = aiRecognitionProbePosterURL(cfg.TMDBImageDomain, tmdbInfo.PosterPath)
	}
	result.DurationMS = time.Since(start).Milliseconds()
	return result
}

func aiRecognitionProbePosterURL(imageDomain string, posterPath string) string {
	posterPath = strings.TrimSpace(posterPath)
	if posterPath == "" {
		return ""
	}
	if strings.HasPrefix(posterPath, "http://") || strings.HasPrefix(posterPath, "https://") {
		return posterPath
	}
	imageDomain = strings.TrimRight(strings.TrimSpace(imageDomain), "/")
	if imageDomain == "" {
		imageDomain = "https://image.tmdb.org"
	}
	if strings.Contains(imageDomain, "/t/p/") {
		return imageDomain + "/" + strings.TrimLeft(posterPath, "/")
	}
	return imageDomain + "/t/p/w342/" + strings.TrimLeft(posterPath, "/")
}

func aiRecognitionProbeVideo(input string, aiResult organizeAIResult) organizeVideoInfo {
	title := strings.TrimSpace(aiResult.Name)
	if title == "" {
		title = strings.TrimSpace(input)
	}
	mediaType := strings.TrimSpace(aiResult.Type)
	if mediaType != "tv" {
		mediaType = "movie"
	}
	season := 0
	if aiResult.Season != nil {
		season = *aiResult.Season
	}
	episode := 0
	if aiResult.Episode != nil {
		episode = *aiResult.Episode
	}
	return organizeVideoInfo{
		OriginalName: title,
		Name:         title,
		Year:         strings.TrimSpace(aiResult.Year),
		TMDBID:       strings.TrimSpace(aiResult.TMDBID),
		Type:         mediaType,
		SeasonNum:    season,
		EpisodeNum:   episode,
		FormatName:   title,
		NameAliases:  []string{strings.TrimSpace(input)},
		ParentName:   title,
	}
}
