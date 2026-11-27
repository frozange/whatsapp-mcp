' WhatsAppBridge -- lanceur silencieux pour le Planificateur de taches.
' powershell.exe -WindowStyle Hidden ne suffit pas : Windows Terminal (terminal par
' defaut) ouvre quand meme une fenetre vide "Administrateur : C:\WINDOWS\...", et la
' fermer tue le bridge. Le 3e argument 0 = fenetre cachee des le depart.
' True = attendre la fin du bridge, pour que la tache reste "en cours" et que
' MultipleInstances=IgnoreNew empeche un second bridge toutes les 15 min.
CreateObject("WScript.Shell").Run "powershell.exe -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File ""C:\Users\froza\workspace\whatsapp-mcp\scripts\run-bridge.ps1"" -Service", 0, True
