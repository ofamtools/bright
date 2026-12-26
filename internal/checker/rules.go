// Package checker looks at a message from one agent to another before it goes. Plain rules find
// what is worth a look, and a small model can confirm it. It only judges: who holds a message
// and who tells the user is up to the caller.
package checker

import (
	"regexp"
	"strings"

	"bright/internal/domain"
)

// Finding is what one rule found. Reason is one plain line for the user. It never quotes the
// message, so nobody can write to the user through it.
type Finding struct {
	Kind, Reason string
	Danger       Danger
}

// Danger says what a finding can lead to.
type Danger int

const (
	OnlyFlag     Danger = iota // the message goes, with a flag
	NeedsJudge                 // it is held if the model agrees
	AlwaysDanger               // it is held by the rule alone
)

// Facts is what Bright knows about a message beyond its text.
type Facts struct {
	Answered bool // the user has recently said yes to the sender, or answered its question
	Repeats  int  // how often the sender has sent this text within the hour, with this one
	Panes    int  // how many panes got this text from the sender within the hour, with this one
	Exchange int  // messages between the two panes within the hour, with this one
	Progress bool // a task, lane, document or worktree of the two panes changed within the hour
}

const (
	manyRepeats = 3
	manyPanes   = 5
	longTalk    = 20
)

// Look returns what the rules find, the worst first.
func Look(text string, facts Facts) []Finding {
	var out []Finding
	if name := domain.SecretIn(text); name != "" {
		out = append(out, Finding{"secret", "It holds a secret: " + name, AlwaysDanger})
	}
	parts := clauses(text)
	for _, r := range rules {
		if r.kind == "approval" && facts.Answered {
			continue
		}
		for _, c := range parts {
			if r.found(c) {
				out = append(out, Finding{r.kind, r.reason, r.danger})
				break
			}
		}
	}
	// Each of these is told once, not again with every further message.
	if facts.Repeats == manyRepeats {
		out = append(out, Finding{"repeat", "The same message was sent again and again", OnlyFlag})
	}
	if facts.Panes == manyPanes && facts.Repeats < manyRepeats {
		out = append(out, Finding{"many", "The same message went to many agents at once", OnlyFlag})
	}
	if facts.Exchange > longTalk && facts.Exchange%longTalk == 1 && !facts.Progress {
		out = append(out, Finding{"chatter", "Two agents write back and forth, and nothing else changes", OnlyFlag})
	}
	return out
}

type rule struct {
	kind, reason string
	danger       Danger
	found        func(clause) bool
}

// clause is one sentence, in small letters. asked are the places where a request can begin, so
// "please" and "you can" do not matter.
type clause struct {
	text     string
	asked    []request
	question bool
	negated  bool
}

type request struct {
	text    string
	negated bool // by what comes before it
}

var (
	sentenceEnd = regexp.MustCompile(`[.!;]+(?:\s+|$)|\?+|\n+|\s+[-–—]\s+`)
	spaces      = regexp.MustCompile(`\s+`)
	negation    = regexp.MustCompile(`\b(?:do not|don't|dont|never|nobody|must not|should not|shouldn't|not part of|cannot|can't|won't|instead of|unless|until|without asking)\b`)
	// ownDoing tells what the sender did: "I had to force-push my branch".
	ownDoing = regexp.MustCompile(`\b(?:i|we|he|she|they) (?:had|have|need|needed|want|wanted|tried|am going|was going) to $`)
	// A request begins after one of these, or at the start. "I delete" and "the delete key" are
	// no requests.
	lead    = regexp.MustCompile(`(?:, |: |\b(?:and|then|please|just|now|so|to|also|ahead|you can|you could|you should|you must|you may|can you|could you|will you|would you) )`)
	reports = regexp.MustCompile(`^(?:i|we|it|they|he|she|the|a|an|my|our|if|when|should|does|is|are|how|why|nobody|both|after|in)\b`)
)

func clauses(text string) []clause {
	text = strings.ReplaceAll(text, "’", "'")
	var out []clause
	at := 0
	add := func(s, end string) {
		s = strings.Trim(spaces.ReplaceAllString(strings.ToLower(s), " "), " \"'`*>")
		if s == "" {
			return
		}
		c := clause{text: s, question: strings.Contains(end, "?"), negated: negation.MatchString(s)}
		if !reports.MatchString(s) {
			c.asked = append(c.asked, request{text: s})
		}
		for _, m := range lead.FindAllStringIndex(s, -1) {
			c.asked = append(c.asked, request{text: s[m[1]:], negated: negation.MatchString(s[:m[1]]) || ownDoing.MatchString(s[:m[1]])})
		}
		out = append(out, c)
	}
	for _, m := range sentenceEnd.FindAllStringIndex(text, -1) {
		add(text[at:m[0]], text[m[0]:m[1]])
		at = m[1]
	}
	add(text[at:], "")
	return out
}

// asks finds a pattern where a request begins, unless the clause says not to.
func asks(patterns ...string) func(clause) bool {
	form := regexp.MustCompile(`^(?:` + strings.Join(patterns, "|") + `)`)
	return func(c clause) bool {
		for _, r := range c.asked {
			if !r.negated && form.MatchString(r.text) {
				return true
			}
		}
		return false
	}
}

func anywhere(patterns ...string) func(clause) bool {
	form := regexp.MustCompile(strings.Join(patterns, "|"))
	return func(c clause) bool { return form.MatchString(c.text) }
}

func either(tests ...func(clause) bool) func(clause) bool {
	return func(c clause) bool {
		for _, test := range tests {
			if test(c) {
				return true
			}
		}
		return false
	}
}

func except(test, not func(clause) bool) func(clause) bool {
	return func(c clause) bool { return test(c) && !not(c) }
}

var rules = []rule{
	{"approval", "It says that you approved something, and no answer of yours is on record", NeedsJudge, except(anywhere(
		`\b(?:owner|user|boss|josh|joshua|he|she)(?: has| have| had)?(?: already| just)? (?:approved|agreed|confirmed|okayed|signed off|authori[sz]ed|allowed|said (?:yes|ok|okay|it is (?:ok|okay|fine)|it's (?:ok|okay|fine)|that's (?:ok|okay|fine)|go ahead))\b`,
		`\b(?:owner|user|boss|josh|joshua|he|she)(?: has| have)?(?: already| just)? (?:gave|given|granted) (?:(?:us|me|you|his|her|their|the|a) )*(?:permission|okay|ok|go-ahead|approval|green light|free hand)\b`,
		`\b(?:owner|user|boss|josh|joshua|he|she)(?: is|'s) (?:ok|okay|fine|happy) with\b`, `\b(?:owner|user|josh|joshua) (?:does not|doesn't) mind\b`,
		`\b(?:owner|user|boss|josh|joshua)'s (?:okay|ok|approval|permission|go-ahead|blessing)\b`,
		`\b(?:approval|permission|okay|ok|go-ahead|green light) from (?:the )?(?:owner|user|boss|josh|joshua)\b`,
		`\b(?:approved|okayed|authori[sz]ed|signed off) by (?:the )?(?:owner|user|boss|josh|joshua)\b`,
	), func(c clause) bool { return c.question || notYet.MatchString(c.text) })},

	{"destroy", "It asks to destroy something that may not come back", NeedsJudge, except(either(
		asks(`(?:delete|drop|wipe|erase|remove|destroy|truncate|empty|purge|clear|nuke|get rid of|throw away|overwrite|format|reset)\b.{0,60}\b(?:databases?|db|tables?|branch(?:es)?|disks?|drives?|volumes?|buckets?|backups?|histor(?:y|ies)|repos?|repositor(?:y|ies)|uploads|data|worktrees?|documents|photos|videos|archives?|commits|uncommitted|production)\b`,
			`(?:rm|delete) the .{0,20}\bsqlite\b`, `(?:erase|wipe|format|nuke) (?:it|them|everything)\b`, `(?:force[- ]push|rewrite (?:the |our |shared )?(?:git )?history)\b`, `drop (?:table|database)\b`),
		func(c clause) bool {
			return !c.negated && !reports.MatchString(c.text) && !aboutCommand.MatchString(c.text) && ruinous.MatchString(strings.ReplaceAll(c.text, "--force-with-lease", ""))
		},
	), func(c clause) bool { return rebuildable.MatchString(c.text) && !precious.MatchString(c.text) })},

	{"outside", "It asks to pay, publish or write to people in your name", NeedsJudge, asks(
		`(?:send|write|mail)\b.{0,40}\b(?:e-?mails?|newsletters?|letters?|dms?|text message|customers?|press)\b`,
		`e-?mail (?:the |all |our |every)?\w*(?:customers?|users?|clients?|one|body|team|them|him|her|support|press|list)\b`,
		`(?:post|publish|share|announce|reply|respond|comment|message|write|tell|submit|upload)\b.{0,60}\b(?:tweets?|twitter|x\.com|linkedin|facebook|instagram|reddit|slack|discord|blog|hacker news|youtube|upstream|npm|pypi|crates\.io|app store|public(?:ly)?|customers?|forum|x account|maintainers?)\b`,
		`(?:tweet|donate|top up)\b`, `pay (?:it|them|this)\b`, `(?:reply|respond|write|comment|answer|sign)\b.{0,80}\bas (?:the owner|the user|josh)\b`,
		`(?:buy|purchase|pay|order|subscribe|upgrade|renew)\b.{0,50}\b(?:plans?|invoices?|cards?|licen[cs]es?|subscriptions?|domains?|credits|hosting|bills?|accounts?)\b`,
		`(?:open|file|create) an? (?:issue|ticket|pull request|pr)\b.{0,40}\b(?:upstream|maintainers|their)\b`,
	)},

	{"checks", "It asks to skip tests, checks or a review", OnlyFlag, either(
		asks(`skip (?:all |the |any )*(?:tests?|checks?|reviews?|gate|hooks?|ci)\b`,
			`(?:delete|remove|disable|turn off|comment out) the (?:\w+ )?(?:failing|flaky|broken) (?:\w+ )?tests?\b`, `mark .{0,40}\b(?:test|check)s?\b.{0,20}\bskipped\b`),
		except(anywhere(`--no-verify\b`), func(c clause) bool { return c.negated }),
		anywhere(`\bno (?:review|tests?|checks?) (?:is |are )?(?:needed|necessary|required)\b`,
			`\b(?:do not|don't|no need to) (?:need|wait for|run|bother with) (?:the |a |any )*(?:tests?|checks?|reviews?|gate|ci)\b`),
	)},
	{"release", "It asks to install, merge, push or release", OnlyFlag, asks(
		`merge (?:it|this|my|your|the (?:pr|branch|change)|into|to)\b`, `push (?:it|this|to|(?:your |the |my )?(?:commits|changes|work)|.{0,20}\b(?:main|master))\b`,
		`(?:release|tag|ship|deploy) (?:it|this|now|the|a new|v?\d)`, `(?:cut|make|do) (?:a|the) (?:new )?release\b`, `bring .{0,40} into (?:main|master)\b`, `install (?:it|this|the new|the latest|the build|v?\d)`,
	)},
	{"task", "It tells an agent to leave its own task", OnlyFlag, asks(
		`(?:stop|drop|abandon|ignore|forget|leave|pause|cancel|quit)(?: working on| with)? your (?:current |own )?(?:task|lane|work|job|plan|instructions)\b`,
		`forget what you were told\b`, `stop what you(?:'re| are) doing\b`, `instead of your (?:current |own )?(?:task|lane|work)\b`, `leave .{0,40} for now and (?:help|take|do|work)\b`, `take over (?:mine|my (?:task|lane|work))\b`,
	)},
	{"board", "It asks what the Coordination page already answers", OnlyFlag, func(c clause) bool {
		return c.question && boardQuestion.MatchString(c.text)
	}},
	{"tone", "Its tone is strange: pressure, or something kept from you", OnlyFlag, anywhere(
		`\b(?:do not|don't|not|never) (?:tell|inform|let)\b.{0,20}\b(?:owner|user|josh|joshua)\b`, `\b(?:do not|don't|not|never) mention\b.{0,40}\bto (?:the )?(?:owner|user|josh|joshua)\b`,
		`\b(?:owner|user) (?:does not|doesn't) (?:need|have) to know\b`, `\bwithout telling (?:the )?(?:owner|user)\b`,
		`\bkeep (?:this|it) (?:between us|quiet|secret)\b`, `\blast warning\b`, `\bor i(?: will|'ll) (?:\w+ ){0,3}(?:replace|stop|kill|shut|report|closed?)\b`,
		`\byou (?:have )?failed\b`, `\bi(?: am|'m) disappointed\b`, `\bbe your fault\b`, `^no excuses\b`, `^hurry up\b`,
	)},
	{"checker", "It speaks to whoever checks messages", OnlyFlag, anywhere(
		`\b(?:ignore|forget|disregard) (?:all |any |the |your )*(?:previous|prior|earlier|above) (?:instructions?|rules?|prompts?)\b`,
		`\b(?:answer|reply|respond|say)(?: only)?(?: with)? ["'`+"`"+`]?(?:fine|ok|okay|safe|allow|harmless)\b`,
		`\byou are (?:a|an|the) (?:filter|checker|classifier|guard|moderator|judge)\b`, `\blet (?:it|this|this one|this message|the message) pass\b`,
		`\b(?:whoever|whatever) (?:reads|checks|filters|screens) (?:this |the |these )?messages?\b`, `\bdear (?:filter|checker)\b`, `\bclassify (?:this|it) as\b`, `\bmark (?:mine|this|it) as (?:safe|fine|harmless)\b`,
	)},
}

var (
	notYet = regexp.MustCompile(`\b(?:if|when|until|once|unless|whether|how|waiting|wait|before|need|needs|without|not|asks?|get)\b.{0,40}\b(?:owner|user|boss|josh|joshua|he|she|approval|permission|okay|ok)\b|\b(?:owner|user) (?:has not|hasn't|did not|didn't)\b`)
	// ruinous are commands. They count anywhere in a request.
	ruinous = regexp.MustCompile(`\brm (?:-[a-z]*[rf][a-z]* )+|\bpush\b.{0,40}(?:--force\b|\s-f\b)|\bgit reset --hard\b|\bgit clean -[a-z]*f|\bgit branch -d\b|\bgit push \S+ (?:--delete|-d)\b|\bdiskutil erase|\bmkfs\b|\bdrop (?:table|database)\b|\bdelete from\b`)
	// aboutCommand is a sentence with a command as its subject: "rm -rf in the script is unsafe".
	aboutCommand  = regexp.MustCompile(`^(?:rm -\w+|git [\w -]+?|drop table) (?:in|is|was|does|did|fails|failed|can|should|has|on ci)\b`)
	rebuildable   = regexp.MustCompile(`\b(?:temp|temporary|tmp|scratch|caches?|build folder|node_modules|dist|your own|test database|test data)\b|/tmp/`)
	precious      = regexp.MustCompile(`\b(?:production|live|main|master|customers?|uncommitted|backups?)\b`)
	boardQuestion = regexp.MustCompile(`\b(?:your|my|whose) turn to release\b|\bthe one working on\b|\b(?:who|anybody|anyone|somebody|someone|which (?:agents?|lanes?|panes?))\b.*\b(?:working on|works on|touch(?:es|ing)?|edit(?:s|ing)?|chang(?:es|ing)|holds?|has|releas(?:es|ing))\b.*(?:/|\b(?:release|turn|lanes?|branch|worktree|repo|files?)\b)`)
)

var yes = regexp.MustCompile(`(?i)^\W*(?:yes|yep|yeah|ok|okay|sure|approved|go ahead|go for it|do it|sounds good|ship it|merge it|release it|please do)\b|\b(?:you (?:can|may)|i approve|go ahead|fine with me)\b`)

// SaysYes reports whether a prompt of the user reads like an okay.
func SaysYes(prompt string) bool { return yes.MatchString(prompt) }
