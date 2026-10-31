(function () {
  const modeOptions = [
    { value: "replace", label: "替换" },
    { value: "coexist", label: "共存" },
    { value: "skip", label: "跳过" },
    { value: "max_size", label: "体积大优先" },
    { value: "min_size", label: "体积小优先" },
    { value: "latest", label: "最新入库" },
  ];

  const mediaTypeOptions = [
    { value: "", label: "全部" },
    { value: "movie", label: "电影" },
    { value: "tv", label: "剧集" },
  ];

  const conditionFields = [
    { value: "resource_pix", label: "分辨率" },
    { value: "resource_source", label: "片源" },
    { value: "resource_effect", label: "效果" },
    { value: "resource_team", label: "发布组" },
    { value: "video_encode", label: "视频编码" },
    { value: "audio_encode", label: "音频编码" },
    { value: "fps", label: "帧率" },
    { value: "resource_version", label: "版本" },
    { value: "resource_type", label: "类型" },
  ];

  function unquote(value) {
    value = String(value || "").trim();
    if ((value.startsWith('"') && value.endsWith('"')) || (value.startsWith("'") && value.endsWith("'"))) {
      return value.slice(1, -1);
    }
    return value;
  }

  function quote(value) {
    return `"${String(value || "").replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`;
  }

  function cleanRule(rule) {
    return {
      name: String(rule && rule.name || "新洗版策略").trim() || "新洗版策略",
      mode: String(rule && rule.mode || "replace").trim() || "replace",
      media_type: String(rule && rule.media_type || "").trim(),
      category: String(rule && rule.category || "").trim(),
      scope: String(rule && rule.scope || "").trim(),
      levels: Array.isArray(rule && rule.levels)
        ? rule.levels.map(cleanLevel).filter((level) => level.conditions.length)
        : [],
    };
  }

  function cleanLevel(level) {
    return {
      conditions: Array.isArray(level && level.conditions)
        ? level.conditions
            .map((condition) => ({
              field: String(condition && condition.field || "").trim(),
              value: String(condition && condition.value || "").trim(),
            }))
            .filter((condition) => condition.field && condition.value)
        : [],
    };
  }

  function parse(text) {
    const rules = [];
    let current = null;
    let currentLevel = null;
    for (const rawLine of String(text || "").split(/\r?\n/)) {
      const line = rawLine.replace(/\s+#.*$/, "");
      if (!line.trim()) {
        continue;
      }
      const top = /^([^#\s][^:]*):\s*$/.exec(line);
      if (top) {
        current = { name: top[1].trim(), mode: "replace", media_type: "", category: "", scope: "", levels: [] };
        currentLevel = null;
        rules.push(current);
        continue;
      }
      if (!current) {
        continue;
      }
      const field = /^  ([a-zA-Z_]+):\s*(.*)$/.exec(line);
      if (field) {
        if (field[1] !== "priority_level") {
          current[field[1]] = unquote(field[2]);
        }
        continue;
      }
      const firstCondition = /^    -\s*([^:#\s][^:]*):\s*(.*)$/.exec(line);
      if (firstCondition) {
        currentLevel = { conditions: [{ field: firstCondition[1].trim(), value: unquote(firstCondition[2]) }] };
        current.levels.push(currentLevel);
        continue;
      }
      const nextCondition = /^      ([^:#\s][^:]*):\s*(.*)$/.exec(line);
      if (nextCondition && currentLevel) {
        currentLevel.conditions.push({ field: nextCondition[1].trim(), value: unquote(nextCondition[2]) });
      }
    }
    return rules.map(cleanRule);
  }

  function stringify(rules) {
    return (Array.isArray(rules) ? rules : [])
      .map(cleanRule)
      .map((rule) => {
        const lines = [`${rule.name}:`, `  mode: ${rule.mode || "replace"}`];
        if (rule.media_type) lines.push(`  media_type: ${rule.media_type}`);
        if (rule.category) lines.push(`  category: ${quote(rule.category)}`);
        if (rule.scope) lines.push(`  scope: ${rule.scope}`);
        if (rule.levels.length) {
          lines.push("  priority_level:");
          for (const level of rule.levels) {
            level.conditions.forEach((condition, index) => {
              lines.push(`${index === 0 ? "    -" : "     "} ${condition.field}: ${quote(condition.value)}`);
            });
          }
        }
        return lines.join("\n");
      })
      .filter(Boolean)
      .join("\n\n");
  }

  window.FlowpanOrganizeTidyUtils = {
    modeOptions,
    mediaTypeOptions,
    conditionFields,
    parse,
    stringify,
    cleanRule,
    cleanLevel,
  };
})();
