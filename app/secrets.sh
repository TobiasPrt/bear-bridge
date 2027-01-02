#!/bin/sh
# Puts what signing and notarizing need into the environment "release" on GitHub.
# The owner runs it on their own Mac, with the files from Apple:
#
#   app/secrets.sh certificate.p12 AuthKey_ABC123.p8          both
#   app/secrets.sh certificate.p12                            only a new certificate
#   app/secrets.sh AuthKey_ABC123.p8                          only a new key
#   app/secrets.sh --check certificate.p12 AuthKey_ABC123.p8  save nothing
#
# It asks for the password of the certificate and for the Issuer ID. It tries
# everything before it saves, prints no secret and deletes no file. CONTRIBUTING.md
# says under "The certificate of the app" where the files come from.
set -eu
repository=TobiasPrt/bear-bridge
certificate='' key='' save=yes
stop() { echo "$1 Nothing was saved." >&2; exit 1; }
usage() { sed -n '2,13s/^# \{0,1\}//p' "$0"; exit 2; }
[ $# -gt 0 ] || usage
for argument; do
	case $argument in
	--check) save=no ;;
	*.p12) certificate=$argument ;;
	*.p8) key=$argument ;;
	*) usage ;;
	esac
done
[ -n "$certificate$key" ] || usage
for file in "$certificate" "$key"; do
	[ -z "$file" ] || [ -r "$file" ] || stop "There is no file $file."
done
if [ $save = yes ]; then
	command -v gh > /dev/null || stop "The command gh is missing. Install it with: brew install gh"
	gh auth status > /dev/null 2>&1 || stop "gh is not signed in. Run: gh auth login"
	gh api "repos/$repository/environments/release" --silent 2> /dev/null ||
		stop "GitHub does not show the environment \"release\" of $repository. Is gh signed in as the owner?"
fi

# The shell hands on secrets through pipes: as arguments, other programs on this
# Mac could see them.
if [ -n "$certificate" ]; then
	printf 'Password of %s (you do not see it while you type): ' "$(basename "$certificate")"
	if [ -t 0 ]; then
		trap 'stty echo' EXIT
		trap 'exit 130' INT TERM
		stty -echo
	fi
	IFS= read -r password || :
	[ ! -t 0 ] || stty echo
	echo
	[ -n "$password" ] || stop "The certificate needs a password. Export it again with one."
	open() { printf '%s\n' "$password" | /usr/bin/openssl pkcs12 -in "$certificate" -passin stdin "$@" 2> /dev/null; }
	public=$(open -nokeys -clcerts) || stop "The password does not open $certificate."
	field() { printf '%s\n' "$public" | /usr/bin/openssl x509 -noout "$@"; }
	field -subject 2> /dev/null | grep -q 'Developer ID Application: ' || stop "This is not a \"Developer ID Application\" certificate."
	field -checkend 0 > /dev/null || stop "The certificate has expired."
	field -issuer | grep -q 'OU *= *G2' || stop "The certificate comes from Apple's old authority, which ends on February 1, 2027. Create one with \"G2 Sub-CA\"."
	open -nocerts -nodes | grep -q 'PRIVATE KEY' || stop "The private key is missing. In Keychain Access, export the certificate under \"My Certificates\"."
	echo "The certificate is good. It is valid until $(field -enddate | cut -d= -f2)."
fi
if [ -n "$key" ]; then
	name=$(basename "$key" .p8) id=''
	case $name in AuthKey_*) id=${name#AuthKey_} ;; esac
	if [ -z "$id" ]; then
		printf 'Key ID: '
		read -r id || :
	fi
	printf 'Issuer ID (above the list of keys in App Store Connect): '
	read -r issuer || :
	[ -n "$id" ] && [ -n "$issuer" ] || stop "The key needs a Key ID and an Issuer ID."
	xcrun notarytool history --key "$key" --key-id "$id" --issuer "$issuer" > /dev/null ||
		stop "Apple does not accept the key. Check the Issuer ID, and that it is a team key with the access \"Developer\"."
	echo "The key is good: Apple accepts it."
fi
if [ $save = no ]; then
	echo "Nothing was saved, because of --check."
	exit
fi

put() { gh secret set "$1" --repo "$repository" --env release > /dev/null && echo "Saved $1."; }
if [ -n "$certificate" ]; then
	base64 -i "$certificate" | tr -d '\n' | put APP_CERTIFICATE
	printf '%s' "$password" | put APP_CERTIFICATE_PASSWORD
fi
if [ -n "$key" ]; then
	put NOTARY_KEY < "$key"
	printf '%s' "$id" | put NOTARY_KEY_ID
	printf '%s' "$issuer" | put NOTARY_ISSUER_ID
fi
echo "Done. Your files are still there. Put them and the password into your password manager, then delete them."
