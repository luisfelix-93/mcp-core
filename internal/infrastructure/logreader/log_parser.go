package logreader

import (
	"regexp"
	"strings"
)

type LogSummary struct {
	TotalLines  int
	ErrorCount  int
	WarnCount   int
	InfoCount   int
	Stacktraces []Stacktrace
	LastErrors  []string
	TimeRange   string
}

type Stacktrace struct {
	ErrorMessage string
	Lines        []string
	LineNumber   int
}

type LogParser struct{}

func NewLogParser() *LogParser {
	return &LogParser{}
}

func (p *LogParser) Parse(content *LogContent) *LogSummary {
	summary := &LogSummary{
		TotalLines: content.TotalLines,
	}

	timeRegex := regexp.MustCompile(`(?i)(?:\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}:\d{2}|\b\d{2}/\d{2}/\d{4} \d{2}:\d{2}:\d{2}\b|(?:\[\d{2}:\d{2}:\d{2}\]))`)

	var firstTime, lastTime string
	var currentStacktrace *Stacktrace

	for i, line := range content.Lines {
		upperLine := strings.ToUpper(line)
		
		isError := strings.Contains(upperLine, "ERROR") || strings.Contains(upperLine, "FATAL") || strings.Contains(upperLine, "PANIC") || strings.Contains(upperLine, "EXCEPTION")
		isWarn := strings.Contains(upperLine, "WARN")
		isInfo := strings.Contains(upperLine, "INFO")

		if isError {
			summary.ErrorCount++
			summary.LastErrors = append(summary.LastErrors, line)
			if len(summary.LastErrors) > 10 {
				summary.LastErrors = summary.LastErrors[1:]
			}
			
			if currentStacktrace != nil && len(currentStacktrace.Lines) > 0 {
				summary.Stacktraces = append(summary.Stacktraces, *currentStacktrace)
			}
			currentStacktrace = &Stacktrace{
				ErrorMessage: line,
				LineNumber:   i + 1,
			}
		} else if isWarn {
			summary.WarnCount++
		} else if isInfo {
			summary.InfoCount++
		}

		if currentStacktrace != nil && !isError {
			if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "  ") || strings.Contains(line, "at ") {
				currentStacktrace.Lines = append(currentStacktrace.Lines, line)
			} else {
				if len(currentStacktrace.Lines) > 0 {
					summary.Stacktraces = append(summary.Stacktraces, *currentStacktrace)
				}
				currentStacktrace = nil
			}
		}

		match := timeRegex.FindString(line)
		if match != "" {
			if firstTime == "" {
				firstTime = match
			}
			lastTime = match
		}
	}

	if currentStacktrace != nil && len(currentStacktrace.Lines) > 0 {
		summary.Stacktraces = append(summary.Stacktraces, *currentStacktrace)
	}

	if firstTime != "" && lastTime != "" {
		summary.TimeRange = firstTime + " → " + lastTime
	}

	return summary
}
