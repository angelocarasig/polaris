#!/bin/sh
echo it\'s fine # real one
cat <<EOF
Don't stop # not a comment
EOF
echo after # real two
cat <<-'END'
	it's quoted # not a comment
	END
case "$x" in
*\'*) echo quote ;; # real three
esac
n=$((1 << 2)) # real four
