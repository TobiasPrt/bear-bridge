#!/bin/sh
# Lets Apple check the signed app or disk image, and attaches the answer, so that
# a Mac opens it without a warning, also offline:
#
#   app/notarize.sh dist/bear-bridge.app
#   app/notarize.sh dist/Bear-Bridge.dmg
#
# It needs NOTARY_KEY, NOTARY_KEY_ID and NOTARY_ISSUER_ID, and prints none of them.
set -eu
target=$1
stop() {
	[ -z "${GITHUB_ACTIONS:-}" ] || printf '::error::'
	echo "$1 Nothing was published. CONTRIBUTING.md says under \"The certificate of the app\" what to do."
	exit 1
}
for name in NOTARY_KEY NOTARY_KEY_ID NOTARY_ISSUER_ID; do
	eval "[ -n \"\${$name:-}\" ]" || stop "The secret $name is missing in the environment \"release\"."
done
umask 077
folder=$(mktemp -d)
trap 'rm -rf "$folder"' EXIT
printf '%s\n' "$NOTARY_KEY" > "$folder/key.p8"
notary() { xcrun notarytool "$@" --key "$folder/key.p8" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER_ID"; }

file=$target
if [ -d "$target" ]; then
	file=$folder/$(basename "$target").zip
	ditto -c -k --keepParent "$target" "$file"
fi
echo "Apple checks $(basename "$target"). This usually takes a few minutes."
# The status decides: notarytool can end well although Apple said no.
notary submit "$file" --wait --timeout 45m --output-format json > "$folder/answer.json" 2> "$folder/problem.txt" || :
value() { plutil -extract "$1" raw -o - "$folder/answer.json" 2>/dev/null || :; }
id=$(value id) status=$(value status)
case $status in
Accepted) ;;
Invalid | Rejected)
	notary log "$id" >&2 || :
	stop "Apple does not accept $(basename "$target"). The reasons are in the lines above."
	;;
*)
	cat "$folder/answer.json" "$folder/problem.txt" >&2
	case $(cat "$folder/answer.json" "$folder/problem.txt") in
	*401*) stop "Apple does not know the key. Check NOTARY_KEY, NOTARY_KEY_ID and NOTARY_ISSUER_ID." ;;
	*403* | *greement*) stop "Apple refuses the key. Sign in at developer.apple.com and App Store Connect, and accept new agreements there." ;;
	esac
	[ -z "$id" ] || stop "Apple has not finished the check yet. The first one of an account can take hours. Run the job again later."
	stop "Apple's answer did not arrive. Run the job again."
	;;
esac
xcrun stapler staple -q "$target" || stop "Apple accepted $(basename "$target"), but its answer could not be attached. Run the job again."
echo "Apple accepted $(basename "$target")."
