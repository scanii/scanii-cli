package file

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// maxFailuresListed bounds the list of failures. A folder where every file was
// rejected should not scroll the summary off the screen.
const maxFailuresListed = 25

// printScan shows the outcome of a process or async command as text, with where
// the time went when perf is set.
func printScan(r *scanReport, perf bool) {
	printPerf := func() {
		if perf {
			r.timings.print(r.elapsed)
		}
	}
	terminal.Print()

	switch {
	case r.outOfCredits:
		printOutOfCredits(r)
		printPerf()
		return
	case r.skipped != "":
		terminal.Print(terminal.Clean(r.path), " is ", r.skipped, ", so it wasn't sent.")
		return
	case r.async:
		printSent(r)
		printPerf()
		return
	case r.files() == 0:
		if r.multi {
			terminal.Print("There are no files to scan in these paths.")
		} else {
			terminal.Print("There are no files to scan in ", terminal.Clean(r.path), ".")
		}
		printCounts([]count{
			{r.emptyFiles, "empty, not scanned"},
			{r.symlinkDirs, "linked directories, skipped"},
		})
		return
	// an archive is one path, but holds several files
	case !r.folder && r.files() == 1:
		if len(r.failed) > 0 {
			printFailedOne(&r.failed[0])
			printPerf()
			return
		}
		for _, list := range [][]resultRecord{r.withFindings, r.clean} {
			for i := range list {
				printResult(&list[i], false)
			}
		}
		printPerf()
		terminal.Print()
		terminal.Print("1 file scanned in ", terminal.FormatDuration(r.elapsed))
		return
	}

	printListed(r)
	terminal.Print(fmt.Sprintf("%s in %s (%s)", terminal.Plural(r.files(), "file"), terminal.FormatDuration(r.elapsed), terminal.FormatBytes(r.bytes)))
	printCounts([]count{
		{uint64(len(r.withFindings)), "with findings"},
		{uint64(len(r.failed)), "failed"},
		{r.cleanCount, "no findings"},
		{r.emptyFiles, "empty, not scanned"},
		{r.symlinkDirs, "linked directories, skipped"},
	})
	printPerf()
}

// printListed shows the files of a folder that are worth a look.
func printListed(r *scanReport) {
	for i := range r.withFindings {
		f := &r.withFindings[i]
		printFindings(f, terminal.Faint("ID "+terminal.Clean(f.id)))
		terminal.Print()
	}
	printFailed(r.failed)
}

// printOutOfCredits shows a run that ended early because the account has no
// credits left, along with everything that was done before that.
func printOutOfCredits(r *scanReport) {
	verb := "scanned"
	if r.async {
		verb = "sent"
	}
	if !r.folder && r.files() == 0 {
		terminal.Error(terminal.NewMessage(errOutOfCredits, ", so sc stopped. The file wasn't ", verb, "."))
		terminal.Print()
		terminal.Print(profile.BillingHint)
		return
	}

	printListed(r)
	done := uint64(len(r.withFindings)+len(r.sent)) + r.cleanCount
	notSent := r.notSent
	if r.archives {
		notSent = 0
	}
	terminal.Error(terminal.NewMessage(errOutOfCredits, ", so sc stopped. ", outOfCreditsStatus(r, done, verb)))
	terminal.Print()
	printCounts([]count{
		{uint64(len(r.withFindings)), "with findings"},
		{uint64(len(r.failed)), "failed"},
		{r.cleanCount, "no findings"},
		{uint64(len(r.sent)), "sent"},
		{notSent, "not " + verb},
		{r.emptyFiles, "empty, not " + verb},
		{r.symlinkDirs, "linked directories, skipped"},
	})
	terminal.Print()
	if len(r.sent) > 0 {
		printSentIDs(r)
		terminal.Print()
	}
	terminal.Print(profile.BillingHint)
}

// outOfCreditsStatus says how far a run got. The files in archives that were not
// opened are not known, so there is no total with them.
func outOfCreditsStatus(r *scanReport, done uint64, verb string) string {
	were := " were "
	if done == 1 {
		were = " was "
	}
	if r.archives {
		return terminal.Plural(done, "file") + were + verb + ", and the rest were not."
	}
	return terminal.FormatNumber(int64(done)) + " of " + terminal.Plural(r.files()+r.notSent, "file") + were + verb + "." // #nosec G115 -- a count of files
}

// printResult shows everything about one scanned file. A stored result, which can
// be from any day and was sent by anyone on the account, also says when it was
// scanned and with what metadata.
func printResult(f *resultRecord, stored bool) {
	if len(f.findings) > 0 {
		printFindings(f)
	} else {
		terminal.Result(terminal.LabelNoFindings, terminal.Clean(f.path))
	}

	// "text/plain; charset=utf-8" is a text/plain file to a person
	contentType, _, _ := strings.Cut(f.contentType, ";")
	rows := []terminal.Row{{Name: "ID", Value: f.id}}
	width := 9
	if stored {
		rows = append(rows, terminal.Row{Name: "Scanned", Value: terminal.FormatTime(f.creationDate)})
		width = 10
	}
	rows = append(rows,
		terminal.Row{Name: "Type", Value: contentType},
		terminal.Row{Name: "Size", Value: terminal.FormatBytes(f.contentLength)},
		terminal.Row{Name: "SHA-1", Value: f.checksum})
	if stored {
		pairs := make([]string, 0, len(f.metadata))
		for _, k := range slices.Sorted(maps.Keys(f.metadata)) {
			pairs = append(pairs, k+"="+f.metadata[k])
		}
		rows = append(rows, terminal.Row{Name: "Metadata", Value: strings.Join(pairs, ", ")})
	}
	for i := range rows {
		rows[i].Value = terminal.Clean(rows[i].Value)
	}
	terminal.Print()
	terminal.Fields(width, rows)
}

func printFindings(f *resultRecord, more ...string) {
	details := make([]string, 0, len(f.findings)+len(more))
	for _, finding := range f.findings {
		details = append(details, terminal.Clean(finding))
	}
	terminal.Result(terminal.LabelFindings, terminal.Clean(f.path), append(details, more...)...)
}

func printFailed(failed []resultRecord) {
	listed := failed[:min(len(failed), maxFailuresListed)]
	for i := range listed {
		printFailedOne(&listed[i])
		terminal.Print()
	}
	if more := len(failed) - len(listed); more > 0 {
		terminal.Print("And ", terminal.FormatNumber(int64(more)), " more that failed.")
		terminal.Print()
	}
}

func printFailedOne(f *resultRecord, more ...string) {
	terminal.Result(terminal.LabelFailed, terminal.Clean(f.path), append([]string{failureText(f.err)}, more...)...)
}

// failureText sets the request ID apart from the reason: it is only there to
// quote to support.
func failureText(err error) string {
	var f *apiFailure
	if errors.As(err, &f) && f.requestID != "" {
		return terminal.Clean(f.reason) + " " + terminal.Faint("(request ID "+terminal.Clean(f.requestID)+")")
	}
	return terminal.Clean(err.Error())
}

type count struct {
	n    uint64
	what string
}

// printCounts lists the counts that are not zero, lined up on the right.
func printCounts(counts []count) {
	number := func(c count) string { return terminal.FormatNumber(int64(c.n)) } // #nosec G115 -- a count of files, nowhere near MaxInt64
	width := 0
	for _, c := range counts {
		width = max(width, len(number(c)))
	}
	for _, c := range counts {
		if c.n > 0 {
			terminal.Print("  ", terminal.Strong(fmt.Sprintf("%*s", width, number(c))), "  ", c.what)
		}
	}
}

// printSent says how to get the results of an async run, which are not ready yet.
func printSent(r *scanReport) {
	if !r.folder && r.files() == 1 {
		if len(r.failed) > 0 {
			printFailedOne(&r.failed[0])
			return
		}
		printSentOne(&r.sent[0], r.profileName)
		return
	}
	printFailed(r.failed)

	what := terminal.Plural(uint64(len(r.sent)), "file")
	if len(r.failed) > 0 {
		what = fmt.Sprintf("%s of %s", terminal.FormatNumber(int64(len(r.sent))), terminal.Plural(r.files(), "file"))
	}
	switch len(r.sent) {
	case 0:
		terminal.Print("Sent ", what, ".")
	case 1:
		terminal.Success("Sent " + what + ". The result isn't ready yet.")
	default:
		terminal.Success("Sent " + what + ". The results aren't ready yet.")
	}
	printCounts([]count{
		{r.emptyFiles, "empty, not sent"},
		{r.symlinkDirs, "linked directories, skipped"},
	})
	if len(r.sent) == 0 {
		return
	}

	terminal.Print()
	printSentIDs(r)
}

// printSentIDs lists the files on their way, and how to get their results.
func printSentIDs(r *scanReport) {
	for i := range r.sent {
		terminal.Print("  ", terminal.Clean(r.sent[i].id), "  ", terminal.Clean(r.sent[i].path))
	}
	terminal.Print()
	terminal.Print("To get one, run:")
	terminal.Print("  ", terminal.Strong(retrieveHint(r.profileName, "ID")))
}

// printSentOne is printSent for a file or a link on its own.
func printSentOne(f *resultRecord, profileName string) {
	terminal.Success(fmt.Sprintf("Sent %s. The result isn't ready yet.", terminal.Strong(terminal.Clean(f.path))))
	terminal.Print()
	terminal.Print("To get it, run:")
	terminal.Print("  ", terminal.Strong(retrieveHint(profileName, terminal.Clean(f.id))))
}
