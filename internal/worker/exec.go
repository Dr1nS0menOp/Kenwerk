// SPDX-License-Identifier: Apache-2.0

package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// ExecRunner runs the outside tools as processes, without a shell. What a tool says on failure
// comes back in the error, its last lines only and with OwnerURL taken out.
type ExecRunner struct {
	// Hide is a value never to show in an error, such as the owner's address.
	Hide string
}

func (r ExecRunner) command(ctx context.Context, c Command) (*exec.Cmd, *bytes.Buffer, func(), error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...) // #nosec G204 -- the name is one of pg_dump, tar or gpg, chosen in code.
	cmd.Env = append(os.Environ(), c.Env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	closeIn := func() {}
	if c.Stdin != "" {
		in, err := os.Open(c.Stdin) // #nosec G304 -- a key file the operator named.
		if err != nil {
			return nil, nil, nil, err
		}
		cmd.Stdin = in
		closeIn = func() { _ = in.Close() } // a file only read; closing it cannot lose data
	}
	return cmd, &stderr, closeIn, nil
}

// Pipe runs from | to.
func (r ExecRunner) Pipe(ctx context.Context, from *Command, to Command) error {
	sink, sinkErr, closeSink, err := r.command(ctx, to)
	if err != nil {
		return err
	}
	defer closeSink()
	if from == nil {
		return r.explain(to.Name, sink.Run(), sinkErr)
	}
	source, sourceErr, closeSource, err := r.command(ctx, *from)
	if err != nil {
		return err
	}
	defer closeSource()
	pipe, err := source.StdoutPipe()
	if err != nil {
		return err
	}
	sink.Stdin = pipe
	if err := source.Start(); err != nil {
		return r.explain(from.Name, err, sourceErr)
	}
	sinkRun := sink.Run()
	// The source must be waited for even when the sink failed, or it stays a zombie.
	if sinkRun != nil {
		_, _ = io.Copy(io.Discard, pipe) // drain, so the source can end
	}
	sourceRun := source.Wait()
	return errors.Join(r.explain(from.Name, sourceRun, sourceErr), r.explain(to.Name, sinkRun, sinkErr))
}

// Feed runs to with what write writes as its input. Its input is closed when write is done, so a
// failed write still lets the tool end; the step then fails and its output is thrown away.
func (r ExecRunner) Feed(ctx context.Context, write func(io.Writer) error, to Command) error {
	sink, sinkErr, closeSink, err := r.command(ctx, to)
	if err != nil {
		return err
	}
	defer closeSink()
	in, err := sink.StdinPipe()
	if err != nil {
		return err
	}
	if err := sink.Start(); err != nil {
		return r.explain(to.Name, err, sinkErr)
	}
	written := write(in)
	closed := in.Close()
	return errors.Join(written, closed, r.explain(to.Name, sink.Wait(), sinkErr))
}

// explain adds the last lines a tool wrote to its failure.
func (r ExecRunner) explain(name string, err error, stderr *bytes.Buffer) error {
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	msg := strings.Join(lines[max(0, len(lines)-3):], " / ")
	if r.Hide != "" {
		msg = strings.ReplaceAll(msg, r.Hide, "<database>")
	}
	return fmt.Errorf("%s: %w: %s", name, err, msg)
}
