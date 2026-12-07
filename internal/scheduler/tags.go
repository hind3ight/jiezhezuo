package scheduler

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

var tagColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func validateTags(input []TaskTag) ([]TaskTag, error) {
	if len(input) > 20 {
		return nil, errors.New("每项任务最多可添加 20 个标签")
	}
	tags := make([]TaskTag, 0, len(input))
	names := make(map[string]bool, len(input))
	for _, tag := range input {
		tag.Name = strings.TrimSpace(tag.Name)
		if tag.Name == "" || utf8.RuneCountInString(tag.Name) > 30 {
			return nil, errors.New("标签名称须为 1 至 30 个字")
		}
		key := strings.ToLower(tag.Name)
		if names[key] {
			return nil, errors.New("同一任务的标签名称不能重复")
		}
		if tag.Color == "" {
			tag.Color = "#54734d"
		}
		if !tagColor.MatchString(tag.Color) {
			return nil, errors.New("标签颜色须为六位十六进制颜色")
		}
		tag.Color = strings.ToLower(tag.Color)
		names[key] = true
		tags = append(tags, tag)
	}
	return tags, nil
}
