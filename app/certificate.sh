#!/bin/sh
# Keeps the certificate for signing in a keychain of its own, in the file
# $KEYCHAIN. Only the release job on GitHub needs this.
#
#   app/certificate.sh add       from APP_CERTIFICATE and APP_CERTIFICATE_PASSWORD
#   app/certificate.sh remove
#
# Nothing of the certificate is printed, and no file of it stays.
set -eu
stop() {
	[ -z "${GITHUB_ACTIONS:-}" ] || printf '::error::'
	echo "$1 Nothing was published. CONTRIBUTING.md says under \"The certificate of the app\" what to do."
	exit 1
}

case ${1:-} in
add)
	: "${KEYCHAIN:?}"
	for name in APP_CERTIFICATE APP_CERTIFICATE_PASSWORD; do
		eval "[ -n \"\${$name:-}\" ]" || stop "The secret $name is missing in the environment \"release\"."
	done
	umask 077
	folder=$(mktemp -d)
	trap 'rm -rf "$folder"' EXIT
	printf '%s' "$APP_CERTIFICATE" | base64 -D > "$folder/certificate.p12" 2>/dev/null ||
		stop "The secret APP_CERTIFICATE is not a .p12 file in base64."

	# The password of the keychain is made up here and forgotten at the end.
	password=$(openssl rand -hex 32)
	security create-keychain -p "$password" "$KEYCHAIN"
	security set-keychain-settings -lut 7200 "$KEYCHAIN"
	security unlock-keychain -p "$password" "$KEYCHAIN"
	security import "$folder/certificate.p12" -k "$KEYCHAIN" -f pkcs12 -P "$APP_CERTIFICATE_PASSWORD" -T /usr/bin/codesign > /dev/null 2>&1 ||
		stop "The certificate cannot be opened. APP_CERTIFICATE and APP_CERTIFICATE_PASSWORD do not belong together."
	# Otherwise macOS would ask in a window whether codesign may use the key.
	security set-key-partition-list -S apple-tool:,apple: -s -k "$password" "$KEYCHAIN" > /dev/null 2>&1 ||
		stop "The file in APP_CERTIFICATE has no private key."
	# codesign finds the certificate and its chain only in the keychains on this
	# list. Deleting the keychain takes it off again. xargs reads the quotes.
	list=$(security list-keychains -d user)
	printf '%s\n"%s"\n' "$list" "$KEYCHAIN" | xargs security list-keychains -d user -s

	security find-identity -p codesigning "$KEYCHAIN" | grep -q '"Developer ID Application: ' ||
		stop "The certificate in APP_CERTIFICATE is not a \"Developer ID Application\" certificate with its private key."
	security find-certificate -c "Developer ID Application: " -p "$KEYCHAIN" > "$folder/certificate.pem"
	openssl x509 -in "$folder/certificate.pem" -noout -checkend 0 > /dev/null || stop "The certificate of the app has expired."
	until=$(openssl x509 -in "$folder/certificate.pem" -noout -enddate | cut -d= -f2)
	echo "The certificate is ready. It is valid until $until."
	if [ -n "${GITHUB_ACTIONS:-}" ] && ! openssl x509 -in "$folder/certificate.pem" -noout -checkend 2592000 > /dev/null; then
		echo "::warning::The certificate of the app expires on $until. CONTRIBUTING.md says under \"The certificate of the app\" how to replace it."
	fi
	;;
remove)
	[ ! -e "${KEYCHAIN:-}" ] || security delete-keychain "$KEYCHAIN"
	;;
*)
	sed -n '2,9s/^# \{0,1\}//p' "$0"
	exit 2
	;;
esac
