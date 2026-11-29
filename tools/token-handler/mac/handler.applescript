-- kadai-bot: moodlemobile://token=… を受け取って、自宅サーバーに渡す（Mac 用）
-- install.sh が ~/Applications/KadaiBotToken.app にして、moodlemobile:// に登録する。

property sshHost : "homeserver"
property remoteCmd : "cd ~/apps/kadai-bot && docker compose run --rm -T kadai-bot token --stdin --strict"

on open location theURL
	if theURL does not start with "moodlemobile://token=" then
		display alert "kadai-bot" message "moodlemobile://token=… の形ではないため、何もしませんでした。" as warning
		return
	end if
	-- トークンはコマンドの引数ではなく、標準入力で渡す
	set tmp to do shell script "mktemp -t kadai-bot"
	try
		do shell script "printf %s " & quoted form of theURL & " > " & quoted form of tmp & " && chmod 600 " & quoted form of tmp
		set res to do shell script "/usr/bin/ssh -o BatchMode=yes -o ConnectTimeout=15 " & sshHost & " " & quoted form of remoteCmd & " < " & quoted form of tmp & " 2>&1"
		do shell script "rm -f " & quoted form of tmp
		display dialog "HOPE のトークンをサーバーに保存しました。" & return & return & res buttons {"OK"} default button "OK" with title "kadai-bot"
	on error errMsg
		do shell script "rm -f " & quoted form of tmp
		display alert "kadai-bot" message "トークンを保存できませんでした。" & return & return & errMsg & return & return & "ターミナルで ssh " & sshHost & " が使えるか確かめてください。" as critical
	end try
end open location

on run
	display dialog "このアプリは、HOPE にログインしたあと自動で呼ばれます。直接開く必要はありません。" buttons {"OK"} default button "OK" with title "kadai-bot"
end run
