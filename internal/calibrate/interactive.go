package calibrate

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// RunInteractive conducts a Predict-Then-Reveal calibration session over in/out:
// for each question it shows concrete examples and options, reads the architect's
// choice before showing ObservedReveal, and returns the collected Answers.
func RunInteractive(in io.Reader, out io.Writer, plan *Plan) ([]Answer, error) {
	if plan == nil {
		return nil, errors.New("calibration plan is nil")
	}

	if in == nil {
		return nil, errors.New("interactive input reader is nil")
	}

	scanner := bufio.NewScanner(in)
	answers := make([]Answer, 0, len(plan.Questions))

	for i := range plan.Questions {
		question := &plan.Questions[i]
		writeQuestionPrompt(out, i+1, len(plan.Questions), question)

		chosen, err := readValidChoice(scanner, out, question)
		if err != nil {
			return nil, err
		}

		answers = append(answers, Answer{
			QuestionID: question.ID,
			Choice:     chosen.Key,
		})

		if question.ObservedReveal != "" {
			_, _ = fmt.Fprintf(out, "  Observed in codebase: %s\n\n", question.ObservedReveal)
		}
	}

	return answers, nil
}

func writeQuestionPrompt(out io.Writer, num, total int, question *Question) {
	_, _ = fmt.Fprintf(out, "[%d/%d] %s (%s): %s\n", num, total, question.ID, question.Kind, question.Prompt)

	for _, ex := range question.Examples {
		_, _ = fmt.Fprintf(out, "  example: %s -> %s (%s:%d)\n", ex.FromPath, ex.ToPath, ex.Kind, ex.Line)
	}

	for _, opt := range question.Options {
		_, _ = fmt.Fprintf(out, "  [%s] %s\n", opt.Key, opt.Label)
	}
}

func readValidChoice(scanner *bufio.Scanner, out io.Writer, question *Question) (Option, error) {
	keys := make([]string, len(question.Options))
	for i, opt := range question.Options {
		keys[i] = opt.Key
	}

	prompt := fmt.Sprintf("Choice [%s]: ", strings.Join(keys, "/"))

	for {
		_, _ = fmt.Fprint(out, prompt)

		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return Option{}, fmt.Errorf("read choice for %s: %w", question.ID, err)
			}

			return Option{}, fmt.Errorf("unexpected EOF waiting for choice on %s", question.ID)
		}

		choice := strings.TrimSpace(scanner.Text())
		if opt, ok := findOption(question.Options, choice); ok {
			return opt, nil
		}

		_, _ = fmt.Fprintf(out, "Invalid choice %q; enter one of [%s].\n", choice, strings.Join(keys, ", "))
	}
}
