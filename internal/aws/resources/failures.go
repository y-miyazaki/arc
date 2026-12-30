package resources

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aws/smithy-go"
)

var (
	// absentCodeParts are lowercase parts of AWS error codes meaning that the item does not exist or is not configured,
	// for example ResourceNotFoundException, NoSuchTagSet, ActivityDoesNotExist and WAFNonexistentItemException.
	absentCodeParts = []string{"notfound", "nosuch", "nonexist", "notexist"}

	// absentMessages maps a generic error code to the lowercase message part with the same meaning
	// (CloudFormation DescribeStacks and ECS DescribeTaskDefinition). It is limited to these codes because
	// an access denied message can also say that a resource does not exist.
	absentMessages = map[string]string{
		"ClientException": "unable to describe task definition",
		"ValidationError": "does not exist",
	}
)

// collectFailures records the API calls that failed while a collector went on with the remaining resources.
// The zero value is ready to use. It is not safe for concurrent use.
type collectFailures struct {
	byOperation map[string]*operationFailure
}

// operationFailure holds the first error of an API operation and the number of failed calls.
type operationFailure struct {
	first error
	count int
}

// Wrap returns the recorded failures, one error per operation in name order, joined with err, the error that stops
// the collector. A nil err means that the collector finished; the result is nil when nothing failed.
func (f *collectFailures) Wrap(err error) error {
	errs := make([]error, 0, len(f.byOperation)+1)
	for _, operation := range slices.Sorted(maps.Keys(f.byOperation)) {
		failure := f.byOperation[operation]
		errs = append(errs, fmt.Errorf("%s failed (%d calls), first error: %w", operation, failure.count, failure.first))
	}
	return errors.Join(append(errs, err)...)
}

// add records err for the API operation. It ignores nil, an item that does not exist or is not configured
// (deleted during the collection, or an optional setting), and errors whose code is in expectedCodes.
func (f *collectFailures) add(operation string, err error, expectedCodes ...string) {
	if err == nil || isAbsent(err) || hasErrorCode(err, expectedCodes...) {
		return
	}
	if failure, ok := f.byOperation[operation]; ok {
		failure.count++
		return
	}
	if f.byOperation == nil {
		f.byOperation = make(map[string]*operationFailure)
	}
	f.byOperation[operation] = &operationFailure{first: err, count: 1}
}

// hasErrorCode reports whether err is an AWS API error with one of the codes.
func hasErrorCode(err error, codes ...string) bool {
	apiErr, ok := errors.AsType[smithy.APIError](err)
	return ok && slices.Contains(codes, apiErr.ErrorCode())
}

// isAbsent reports whether err means that the requested item does not exist or is not configured.
func isAbsent(err error) bool {
	apiErr, ok := errors.AsType[smithy.APIError](err)
	if !ok {
		return false
	}
	code := strings.ToLower(apiErr.ErrorCode())
	if slices.ContainsFunc(absentCodeParts, func(part string) bool { return strings.Contains(code, part) }) {
		return true
	}
	message, ok := absentMessages[apiErr.ErrorCode()]
	return ok && strings.Contains(strings.ToLower(apiErr.ErrorMessage()), message)
}
