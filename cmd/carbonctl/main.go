// carbonctl is the server that owns the printer and the command line that
// calls it. `carbonctl serve` is the server; every other command is one
// operation of the server's API, read from its OpenAPI document.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/client"
)

// version is set when the package is built.
var version = "development"

const (
	defaultServer     = "http://127.0.0.1:9086"
	serverEnvironment = "CARBONCTL_SERVER"
)

const usage = `carbonctl owns an Elegoo Centauri Carbon and serves it over an HTTP API.

  carbonctl serve --printer <address>     run the server
  carbonctl watch                         follow the printer on a full-screen terminal page
  carbonctl <operation> [--name value]    call one operation of a running server
  carbonctl wait                          follow the job underway until it ends
  carbonctl help <operation>              show an operation's arguments

The server is %s unless --server or %s names another.
Operations:

%s`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "carbonctl:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, words []string, output, journal io.Writer) error {
	operations, err := client.Operations(api.Document)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		words = []string{"help"}
	}
	switch words[0] {
	case "serve":
		return serve(ctx, words[1:], journal)
	case "wait":
		return wait(ctx, operations, words[1:], output)
	case "watch":
		return watch(ctx, words[1:], output, journal)
	case "version", "--version":
		fmt.Fprintln(output, version)
		return nil
	case "help", "--help", "-h":
		if len(words) > 1 {
			operation, found := client.Find(operations, words[1])
			if !found {
				return fmt.Errorf("there is no operation %q", words[1])
			}
			fmt.Fprint(output, client.OperationUsage(operation))
			return nil
		}
		fmt.Fprintf(output, usage, defaultServer, serverEnvironment, client.Usage(operations))
		return nil
	}
	operation, found := client.Find(operations, words[0])
	if !found {
		return fmt.Errorf("there is no operation %q; `carbonctl help` lists them", words[0])
	}
	if slices.ContainsFunc(words[1:], isHelpWord) {
		fmt.Fprint(output, client.OperationUsage(operation))
		return nil
	}
	return call(ctx, operation, words[1:], output)
}

// isHelpWord says the word asks what an operation takes, where a person
// expects to ask it: after the operation's name.
func isHelpWord(word string) bool {
	return word == "--help" || word == "-h"
}

// call runs one operation against the server and prints its answer. The
// words --server, --file and --output are the command line's own; the rest
// are the operation's arguments.
func call(ctx context.Context, operation client.Operation, words []string, output io.Writer) error {
	server := serverFromEnvironment()
	var filePath, outputPath string
	own := map[string]*string{"--server": &server, "--file": &filePath, "--output": &outputPath}
	var rest []string
	for index := 0; index < len(words); index++ {
		name, value, hasValue := strings.Cut(words[index], "=")
		target, isOwn := own[name]
		switch {
		case !isOwn:
			rest = append(rest, words[index])
		case hasValue:
			*target = value
		case index+1 < len(words):
			index++
			*target = words[index]
		default:
			return fmt.Errorf("%s needs a value", name)
		}
	}
	arguments, err := client.ParseArguments(operation, rest)
	if err != nil {
		return err
	}
	var file io.Reader
	if filePath != "" {
		opened, err := os.Open(filePath)
		if err != nil {
			return err
		}
		defer opened.Close()
		file = opened
	}
	caller := client.Client{BaseURL: server}
	if operation.IsStream {
		return follow(ctx, caller, operation, arguments, output)
	}
	if operation.AnswersFile {
		return download(ctx, caller, operation, arguments, outputPath, output)
	}
	result, err := caller.Call(ctx, operation, arguments, file)
	if err != nil {
		return err
	}
	return show(result, outputPath, output)
}

func serverFromEnvironment() string {
	if server := os.Getenv(serverEnvironment); server != "" {
		return server
	}
	return defaultServer
}

// follow copies a stream to the output until it ends or the command is
// interrupted.
func follow(ctx context.Context, caller client.Client, operation client.Operation, arguments map[string]any, output io.Writer) error {
	response, err := open(ctx, caller, operation, arguments)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if _, err := io.Copy(output, response.Body); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// open calls an operation whose answer is read as it comes, and turns a
// failed answer into its reason.
func open(ctx context.Context, caller client.Client, operation client.Operation, arguments map[string]any) (*http.Response, error) {
	response, err := caller.Open(ctx, operation, arguments, nil)
	if err != nil || response.StatusCode < http.StatusBadRequest {
		return response, err
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	return nil, errors.New(client.Result{StatusCode: response.StatusCode, MediaType: "application/problem+json", Body: body}.Problem())
}

// download writes a file the server answers with to the output, or to the
// file --output names, without holding it in memory.
func download(ctx context.Context, caller client.Client, operation client.Operation, arguments map[string]any, outputPath string, output io.Writer) (err error) {
	response, err := open(ctx, caller, operation, arguments)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if outputPath == "" {
		_, err = io.Copy(output, response.Body)
		return err
	}
	file, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	written, err := io.Copy(file, response.Body)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	fmt.Fprintf(output, "wrote %d bytes to %s\n", written, outputPath)
	return nil
}

func show(result client.Result, outputPath string, output io.Writer) error {
	switch {
	case result.IsError():
		return errors.New(result.Problem())
	case outputPath != "":
		if err := os.WriteFile(outputPath, result.Body, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(output, "wrote %d bytes of %s to %s\n", len(result.Body), result.MediaType, outputPath)
	case result.IsJSON():
		var indented bytes.Buffer
		if err := json.Indent(&indented, result.Body, "", "  "); err != nil {
			return err
		}
		fmt.Fprintln(output, strings.TrimSpace(indented.String()))
	case len(result.Body) == 0:
	case strings.HasPrefix(result.MediaType, "text/"):
		_, err := output.Write(result.Body)
		return err
	default:
		return fmt.Errorf("the answer is %s; name a file for it with --output", result.MediaType)
	}
	return nil
}
