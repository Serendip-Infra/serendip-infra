set -u
N=serendip-t034-control-plane
C="--connect-to t034.test:443:$N:30443 --connect-to development-org1.t034.test:443:$N:30443 --connect-to t034.test:80:$N:30080 --connect-to development-org1.t034.test:80:$N:30080"
echo "== versions"; curl --version | head -1; openssl version
echo "== 1 console through passthrough (CA-verified)"; curl -sS $C --cacert /w/t034-ca.crt https://t034.test/ ; echo "exit=$?"
echo "== 1b certificate the console name gets"; openssl s_client -connect $N:30443 -servername t034.test </dev/null 2>/dev/null | openssl x509 -noout -subject -ext subjectAltName
echo "== 2 app over HTTPS (CA-verified)"; curl -sS $C --cacert /w/t034-ca.crt https://development-org1.t034.test/web-http/ | grep -o '<title>.*</title>'; echo "exit=$?"
echo "== 2b certificate the app name gets"; openssl s_client -connect $N:30443 -servername development-org1.t034.test </dev/null 2>/dev/null | openssl x509 -noout -subject -ext subjectAltName
echo "== 3 app over HTTP"; curl -sS -o /dev/null -w "%{http_code} %{redirect_url}\n" $C http://development-org1.t034.test/web-http/
echo "== 4 console name over HTTP"; curl -sS -o /dev/null -w "%{http_code} %{redirect_url}\n" $C http://t034.test/
echo "== 5 pin right, --insecure"; curl -sS $C --insecure --pinnedpubkey "sha256//$(cat /w/pin-right.txt)" https://t034.test/pin-right; echo "exit=$?"
echo "== 6 pin wrong, --insecure"; curl -sS $C --insecure --pinnedpubkey "sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" https://t034.test/pin-wrong; echo "exit=$?"
echo "== 7 pin of the console key against the app name (wildcard), --insecure"; curl -sS $C --insecure --pinnedpubkey "sha256//$(cat /w/pin-right.txt)" https://development-org1.t034.test/web-http/ -o /dev/null; echo "exit=$?"
