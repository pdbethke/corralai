// SPDX-License-Identifier: Elastic-2.0

// Command clacheck fails a pull request whose authors have not signed the
// contributor license agreement (CLA.md).
//
// A contributor signs by adding their own entry to signatures/cla.json in
// their own pull request. The check therefore needs only a read-only token and
// the ordinary `pull_request` event. The action it replaced took signatures as
// comments, which needed `pull_request_target` and a token that could write to
// main; GitHub began refusing that event on public repositories by default,
// and from 2026-12-05 every run on a pull request ended before it started,
// unnoticed, because the check was not a required one.
//
// What it cannot do: `pull_request` runs the workflow and this program from the
// pull request itself, so a contributor could edit either to pass. That edit is
// in the diff, as it is for every other gate here; read changes to them.
// Co-authored-by trailers are not read.
//
// It lives in scripts/ and not cmd/ because scripts/gen-cli-docs.sh publishes a
// CLI reference page for every directory in cmd/.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

// statement is what a signature says, word for word.
const statement = "I have read the CLA Document and I hereby sign the CLA"

// exempt are the accounts that need no signature, by GitHub account id: the
// maintainer the agreement is with, and the two tools whose commits he takes
// responsibility for by merging them.
var exempt = map[int64]string{
	425471:   "pdbethke",
	81847:    "claude", // noreply@anthropic.com is linked to this account
	49699333: "dependabot[bot]",
}

type account struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
}

type commit struct {
	SHA string `json:"sha"`
	// Author is nil when GitHub ties the commit's email to no account.
	Author *account `json:"author"`
}

type signature struct {
	Name      string `json:"name"`
	ID        int64  `json:"id"`
	Statement string `json:"statement"`
}

type signatures struct {
	SignedContributors []signature `json:"signedContributors"`
}

func (s signatures) has(id int64) bool {
	for _, e := range s.SignedContributors {
		if e.ID == id {
			return true
		}
	}
	return false
}

// check returns what stops the pull request, or nothing. base is the
// signature file on the branch being merged into and head the file as the
// pull request leaves it.
func check(author account, commits []commit, base, head signatures) []string {
	var problems []string
	if len(commits) == 0 {
		problems = append(problems, "no commits to check")
	}
	signed := func(id int64) bool { return base.has(id) }
	for _, e := range head.SignedContributors {
		switch {
		case base.has(e.ID):
		case e.ID != author.ID || e.Name != author.Login:
			problems = append(problems, fmt.Sprintf("this pull request adds a signature for %s (id %d), but %s (id %d) opened it: each contributor signs in a pull request of their own", e.Name, e.ID, author.Login, author.ID))
		case e.Statement != statement:
			problems = append(problems, fmt.Sprintf("the signature for %s does not carry the statement %q", e.Name, statement))
		default:
			signed = func(id int64) bool { return id == author.ID || base.has(id) }
		}
	}
	seen := map[int64]bool{}
	need := func(a account) {
		if seen[a.ID] {
			return
		}
		seen[a.ID] = true
		if _, ok := exempt[a.ID]; !ok && !signed(a.ID) {
			problems = append(problems, fmt.Sprintf("%s has not signed the CLA. To sign, %s adds this entry to signedContributors in signatures/cla.json, in a pull request they open:\n  %s", a.Login, a.Login, entryFor(a)))
		}
	}
	need(author)
	for _, c := range commits {
		if c.Author == nil {
			problems = append(problems, fmt.Sprintf("commit %.12s has an author email that belongs to no GitHub account, so nobody can be asked to sign for it: add the email to your account, or amend the commit's author", c.SHA))
			continue
		}
		need(*c.Author)
	}
	return problems
}

// entryFor is the entry a signs with, ready to paste.
func entryFor(a account) string {
	b, err := json.Marshal(signature{Name: a.Login, ID: a.ID, Statement: statement})
	if err != nil { // a struct of two strings and a number always marshals
		panic(err)
	}
	return string(b)
}

func parseSignatures(b []byte) (signatures, error) {
	var s signatures
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return s, errors.New("text after the signature list")
	}
	if s.SignedContributors == nil {
		return s, errors.New("no signedContributors list")
	}
	return s, nil
}

// parseCommits reads one JSON object per commit and refuses a list that is not
// the whole pull request, whose missing commits would otherwise go unchecked.
func parseCommits(b []byte, want int) ([]commit, error) {
	var cs []commit
	dec := json.NewDecoder(bytes.NewReader(b))
	for {
		var c commit
		err := dec.Decode(&c)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if c.Author != nil && c.Author.ID == 0 {
			c.Author = nil
		}
		cs = append(cs, c)
	}
	if len(cs) != want {
		return nil, fmt.Errorf("read %d of the pull request's %d commits (GitHub lists at most 250)", len(cs), want)
	}
	return cs, nil
}

func main() {
	login := flag.String("author", "", "REQUIRED: login of the account that opened the pull request")
	id := flag.Int64("author-id", 0, "REQUIRED: that account's GitHub id")
	count := flag.Int("commit-count", 0, "REQUIRED: how many commits the pull request has")
	commitsFile := flag.String("commits", "", "REQUIRED: file of the pull request's commits, one {sha, author} object each")
	baseFile := flag.String("base", "", "REQUIRED: the signature file on the branch being merged into")
	headFile := flag.String("head", "", "REQUIRED: the signature file as the pull request leaves it")
	flag.Parse()
	if *login == "" || *id == 0 || *count == 0 || *commitsFile == "" || *baseFile == "" || *headFile == "" {
		fmt.Fprintln(os.Stderr, "clacheck: every flag is required")
		flag.Usage()
		os.Exit(2)
	}
	base, err := readSignatures(*baseFile)
	exitOn(err)
	head, err := readSignatures(*headFile)
	exitOn(err)
	b, err := os.ReadFile(*commitsFile)
	exitOn(err)
	commits, err := parseCommits(b, *count)
	exitOn(err)

	problems := check(account{Login: *login, ID: *id}, commits, base, head)
	for _, p := range problems {
		fmt.Println("FAIL: " + p)
	}
	if len(problems) > 0 {
		fmt.Println("The agreement is CLA.md; CONTRIBUTING.md says how to sign it.")
		os.Exit(1)
	}
	fmt.Printf("OK: the CLA covers all %d commit(s)\n", len(commits))
}

func readSignatures(path string) (signatures, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- the workflow names the file
	if err != nil {
		return signatures{}, err
	}
	s, err := parseSignatures(b)
	if err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "clacheck:", err)
		os.Exit(2)
	}
}
