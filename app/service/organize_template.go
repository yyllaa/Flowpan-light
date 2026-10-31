package service

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	organizeTemplateValuePattern = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)(?::([^{}]+))?\}`)
	organizeJinjaValuePattern    = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_]*)(?::([^{}]+))?\s*\}\}`)
	organizeJinjaIfPattern       = regexp.MustCompile(`(?s)\{%\s*if\s+([A-Za-z_][A-Za-z0-9_]*)\s*%\}(.*?)\{%\s*endif\s*%\}`)
)

func renderOrganizeTemplate(template string, data map[string]any) string {
	var result string
	var ok bool
	if strings.Contains(template, "{{") || strings.Contains(template, "{%") {
		result, ok = renderOrganizeJinjaBlock(template, data, false)
	} else {
		result, ok = renderOrganizeBlock(template, data, false)
	}
	if !ok {
		return ""
	}
	result = strings.ReplaceAll(result, "[[", "{")
	result = strings.ReplaceAll(result, "]]", "}")
	result = sanitizeCloudName(result)
	return result
}

func renderOrganizeJinjaBlock(template string, data map[string]any, strict bool) (string, bool) {
	for {
		match := organizeJinjaIfPattern.FindStringSubmatchIndex(template)
		if match == nil {
			break
		}
		key := strings.TrimSpace(template[match[2]:match[3]])
		body := template[match[4]:match[5]]
		replacement := ""
		if value, ok := data[key]; ok && !isEmptyOrganizeTemplateValue(value) {
			rendered, ok := renderOrganizeJinjaBlock(body, data, true)
			if !ok && strict {
				return "", false
			}
			if ok {
				replacement = rendered
			}
		}
		template = template[:match[0]] + replacement + template[match[1]:]
	}
	return renderOrganizeJinjaText(template, data, strict)
}

func renderOrganizeJinjaText(text string, data map[string]any, strict bool) (string, bool) {
	ok := true
	result := organizeJinjaValuePattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := organizeJinjaValuePattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		value, exists := data[parts[1]]
		if !exists || isEmptyOrganizeTemplateValue(value) {
			if strict {
				ok = false
			}
			return ""
		}
		return formatOrganizeTemplateValue(value, parts[2])
	})
	return result, ok
}

func renderOrganizeBlock(template string, data map[string]any, strict bool) (string, bool) {
	var out strings.Builder
	for index := 0; index < len(template); {
		ch := template[index]
		if ch == '\\' && index+1 < len(template) && (template[index+1] == '<' || template[index+1] == '>') {
			out.WriteByte(template[index+1])
			index += 2
			continue
		}
		if ch != '<' {
			next := index + 1
			for next < len(template) && template[next] != '<' {
				if template[next] == '\\' && next+1 < len(template) && (template[next+1] == '<' || template[next+1] == '>') {
					break
				}
				next++
			}
			text, ok := renderOrganizeText(template[index:next], data, strict)
			if !ok {
				return "", false
			}
			out.WriteString(text)
			index = next
			continue
		}
		end := findOrganizeBlockEnd(template, index)
		if end < 0 {
			text, ok := renderOrganizeText(template[index:], data, strict)
			if !ok {
				return "", false
			}
			out.WriteString(text)
			break
		}
		blockHead := template[index+1 : end]
		blockName, hidden, body := parseOrganizeNamedBlock(blockHead)
		rendered, ok := renderOrganizeBlock(body, data, true)
		if !ok || rendered == "" {
			index = end + 1
			continue
		}
		if blockName != "" {
			data[blockName] = rendered
		}
		if !hidden {
			out.WriteString(rendered)
		}
		index = end + 1
	}
	return out.String(), true
}

func renderOrganizeText(text string, data map[string]any, strict bool) (string, bool) {
	ok := true
	result := organizeTemplateValuePattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := organizeTemplateValuePattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		value, exists := data[parts[1]]
		if !exists || isEmptyOrganizeTemplateValue(value) {
			if strict {
				ok = false
			}
			return ""
		}
		return formatOrganizeTemplateValue(value, parts[2])
	})
	return result, ok
}

func findOrganizeBlockEnd(template string, start int) int {
	depth := 0
	for index := start; index < len(template); index++ {
		if template[index] == '\\' {
			index++
			continue
		}
		switch template[index] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				return index
			}
		}
	}
	return -1
}

func parseOrganizeNamedBlock(block string) (string, bool, string) {
	hidden := strings.HasPrefix(block, "?{{")
	prefix := "{{"
	if hidden {
		prefix = "?{{"
	}
	if !strings.HasPrefix(block, prefix) {
		return "", false, block
	}
	end := strings.Index(block, "}}")
	if end < 0 {
		return "", false, block
	}
	name := strings.TrimSpace(block[len(prefix):end])
	if name == "" {
		return "", false, block
	}
	return name, hidden, block[end+2:]
}

func isEmptyOrganizeTemplateValue(value any) bool {
	if value == nil {
		return true
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed) == ""
	case int:
		return typed == 0
	case int64:
		return typed == 0
	case float64:
		return typed == 0
	case bool:
		return !typed
	}
	return strings.TrimSpace(fmt.Sprint(value)) == ""
}

func formatOrganizeTemplateValue(value any, format string) string {
	if format == "" {
		return fmt.Sprint(value)
	}
	if strings.HasSuffix(format, "d") {
		width := 0
		format = strings.TrimSuffix(format, "d")
		if strings.HasPrefix(format, "0") {
			width, _ = strconv.Atoi(strings.TrimPrefix(format, "0"))
		}
		n := int64(0)
		switch typed := value.(type) {
		case int:
			n = int64(typed)
		case int64:
			n = typed
		case float64:
			n = int64(typed)
		case string:
			n, _ = strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		}
		if width > 0 {
			return fmt.Sprintf("%0*d", width, n)
		}
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprint(value)
}

func sanitizeCloudName(value string) string {
	value = strings.TrimSpace(value)
	replacer := strings.NewReplacer("/", " ", "\\", " ", "\r", " ", "\n", " ", "\t", " ")
	value = replacer.Replace(value)
	value = strings.Join(strings.Fields(value), " ")
	value = strings.Trim(value, " .")
	return value
}
