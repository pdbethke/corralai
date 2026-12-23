// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"strings"
	"testing"
)

var (
	owner = account{Login: "pdbethke", ID: 425471}
	alice = account{Login: "alice", ID: 1001}
	bob   = account{Login: "bob", ID: 1002}
)

func sigs(as ...account) signatures {
	var s signatures
	for _, a := range as {
		s.SignedContributors = append(s.SignedContributors, signature{Name: a.Login, ID: a.ID, Statement: statement})
	}
	return s
}

func commitsBy(as ...account) []commit {
	var cs []commit
	for i := range as {
		cs = append(cs, commit{SHA: strings.Repeat("a", 39) + string(rune('0'+i)), Author: &as[i]})
	}
	return cs
}

func TestCheck(t *testing.T) {
	claude := account{Login: "claude", ID: 81847}
	impostor := account{Login: "pdbethke", ID: 9}
	reworded := sigs(alice)
	reworded.SignedContributors[0].Statement = "I agree"
	cases := []struct {
		name       string
		author     account
		commits    []commit
		base, head signatures
		want       []string // a substring of each problem, in order; none means it passes
	}{
		{"the owner needs no signature", owner, commitsBy(owner, claude), sigs(), sigs(), nil},
		{"an unsigned contributor is asked to sign", alice, commitsBy(alice), sigs(), sigs(), []string{"alice has not signed"}},
		{"a contributor signs in their own pull request", alice, commitsBy(alice), sigs(), sigs(alice), nil},
		{"a signature already on the base branch covers later work", alice, commitsBy(alice), sigs(alice), sigs(alice), nil},
		{"a branch older than the signature is covered by the base branch", alice, commitsBy(alice), sigs(alice), sigs(), nil},
		{"nobody signs for someone else", alice, commitsBy(alice, bob), sigs(), sigs(alice, bob),
			[]string{"adds a signature for bob", "bob has not signed"}},
		{"the owner does not sign for a contributor", owner, commitsBy(owner, alice), sigs(), sigs(alice),
			[]string{"adds a signature for alice", "alice has not signed"}},
		{"every commit's author must have signed, not only who opened the pull request", alice, commitsBy(alice, bob), sigs(alice), sigs(alice),
			[]string{"bob has not signed"}},
		{"whoever opened the pull request must have signed, whatever the commits claim", alice, commitsBy(claude), sigs(), sigs(),
			[]string{"alice has not signed"}},
		{"an account is known by its id, because a login can be taken by someone else", impostor, commitsBy(impostor), sigs(), sigs(),
			[]string{"pdbethke has not signed"}},
		{"a commit GitHub ties to no account cannot be attributed", alice, []commit{{SHA: "abcdef1234567890"}}, sigs(alice), sigs(alice),
			[]string{"abcdef123456"}},
		{"a signature carries the exact statement", alice, commitsBy(alice), sigs(), reworded,
			[]string{"does not carry the statement", "alice has not signed"}},
		{"no commits is not a pass", alice, nil, sigs(alice), sigs(alice), []string{"no commits"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := check(c.author, c.commits, c.base, c.head)
			if len(got) != len(c.want) {
				t.Fatalf("got %d problems, want %d: %q", len(got), len(c.want), got)
			}
			for i := range c.want {
				if !strings.Contains(got[i], c.want[i]) {
					t.Errorf("problem %d = %q, want it to contain %q", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestParseSignaturesRefusesWhatItCannotRead(t *testing.T) {
	for _, bad := range []string{
		``, `{}`, `{"signedContributors": null}`, `[]`,
		`{"signedContributors": [{"name": "alice", "statment": "typo"}]}`,
		`{"signedContributors": []} trailing`,
	} {
		if _, err := parseSignatures([]byte(bad)); err == nil {
			t.Errorf("parseSignatures(%q) was accepted", bad)
		}
	}
	if s, err := parseSignatures([]byte(`{"signedContributors": []}`)); err != nil || len(s.SignedContributors) != 0 {
		t.Errorf("an empty list is a list: got %v, %v", s, err)
	}
}

// The entry the check prints is what a contributor pastes, so it must itself pass.
func TestThePrintedEntryIsAccepted(t *testing.T) {
	s, err := parseSignatures([]byte(`{"signedContributors": [` + entryFor(alice) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := check(alice, commitsBy(alice), sigs(), s); len(got) != 0 {
		t.Errorf("the entry the check prints was refused: %q", got)
	}
}

func TestParseCommitsReadsEveryPageAndRefusesAShortList(t *testing.T) {
	// `gh api --paginate --jq '.[] | {sha, author}'` prints one object per commit,
	// page after page. GitHub writes an unknown author as null or as {}.
	pages := []byte(`{"sha":"a1","author":{"login":"alice","id":1001}}
{"sha":"b2","author":null}
{"sha":"c3","author":{}}`)
	got, err := parseCommits(pages, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Author.ID != 1001 || got[1].Author != nil || got[2].Author != nil {
		t.Errorf("got %+v", got)
	}
	// GitHub lists at most 250 commits of a pull request; the rest would go unchecked.
	if _, err := parseCommits(pages, 251); err == nil {
		t.Error("a list shorter than the pull request was accepted")
	}
}
