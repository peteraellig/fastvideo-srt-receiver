# fastvideo SRT Receiver – Änderungen

## 0.2.8 · 4. Dezember 2026

- NDI-Ausgang: Ton war 20 dB zu laut, jetzt richtig.
- Empfangskachel: neue Einstellung «Audio to the output»: alle Kanäle, eine Stereogruppe 1–8 oder ein Kanal 1–16 auf beiden Seiten. Die Pegelanzeige zeigt alle empfangenen Kanäle, die ausgegebenen umrahmt.

## 0.2.7 · 4. Dezember 2026

- NDI: Jede Empfangskachel kann ihr Bild statt über OMT auch über NDI ausgeben, unter eigenem Namen. Pro Kachel entweder OMT oder NDI, nicht beides. NDI komprimiert jedes Bild auf dem Prozessor; bei 4K besser nur einen Kanal verwenden.
- Die Sendekachel (Rückkanal) kann eine NDI-Quelle als Eingang nehmen, z. B. einen vMix-Ausgang. Die Liste wird bei jedem Öffnen des Fensters neu gesucht.
- NDI braucht die NDI Runtime oder die NDI Tools (ndi.video/tools). Fehlen sie, steht «NDI runtime missing» in der Liste; alles andere läuft wie bisher.

## 0.2.6 · 4. Dezember 2026

- Weniger übersprungene Bilder auf ausgelasteten Rechnern: Zurückholen von der Grafikkarte und Senden laufen jetzt gleichzeitig in zwei Abläufen statt nacheinander. Der Speicher für die Bilder wird wiederverwendet, statt für jedes 4K-Bild neu angelegt. Auf einer Arc B580 sank die Ausgabe von rund 9 ms pro Bild auf zwei parallele Stufen von 2,7 und 3,7 ms.
- OMT bekommt das Bild direkt im Format des Decoders (NV12), die Umwandlung entfällt. Halbbilder und SDI werden wie bisher umgewandelt.
- Die Bildabläufe sind bei Windows als Video-Wiedergabe angemeldet und werden neben vMix weniger verdrängt.

## 0.2.5 · 4. Dezember 2026

- Die Verzögerung wächst nicht mehr, wenn der Rechner kurz nicht mit dem Decodieren nachkommt. Das Bild wird jetzt in einem eigenen Ablauf von der Grafikkarte geholt, der Decoder arbeitet derweil am nächsten Bild weiter. Gemessen mit 4K50: auf einer Arc B580 vorher höchstens rund 80 Bilder pro Sekunde, jetzt bis rund 400.
- Liegt trotzdem mehr als 0,3 s Stream im Rückstand, wirft der Receiver das Wartende weg, fordert beim Sender ein Schlüsselbild an und ist danach wieder live. Im Log steht dann «BEHIND».
- Bei «Decoder: Auto» kommt Intel QSV jetzt vor Direct3D 11, weil QSV das Bild auf Intel-Karten schneller zurückgibt.
- Die OMT-Ausgabe verschickt das Bild ohne vorherige Kopie, ein 4K-Bild braucht rund 1 ms weniger.

## 0.2.4 · 4. Dezember 2026

- Rückweg (Sendekachel): Intel Quick Sync arbeitet jetzt ganz auf der Grafikkarte, wie NVIDIA: Das Bild wird einmal hochgeladen, dort umgewandelt und direkt kodiert. Bei mehreren Intel-Grafiken nimmt der Receiver die mit dem meisten eigenen Speicher, also eine Arc-Karte statt der Grafik im Prozessor.
- Über 1080p sind bei Quick Sync zwei Bilder gleichzeitig in Arbeit. Gemessen mit 4K50 auf einer Arc B580: vorher rund 25 ms pro Bild und etwa jedes vierte Bild verworfen, jetzt 50 Bilder pro Sekunde ohne verworfene Bilder, bei höchstens einem Bild mehr Latenz.

## 0.2.3 · 4. Dezember 2026

- Rückweg (Sendekachel): Bei «Key pictures» gibt es noch vier Möglichkeiten, wie im Sender: On request, alle 2 s, jede Sekunde, Intra refresh. Wer «Intra refresh · key picture every 10 s» oder «Every second · 0.1 s buffer» eingestellt hatte, bekommt automatisch «alle 2 s».
- Die Hilfe zu «Key pictures» ist neu geschrieben, mit Faustregel. Der falsche Satz, die SRT Bridge gebe Anforderungen von Schlüsselbildern nicht weiter, ist entfernt.

## 0.2.2 · 4. Dezember 2026 (gebaut, nicht verteilt)

- Der Receiver hat ab jetzt dieselbe Versionsnummer wie der Sender, deshalb der Sprung von 0.1.22 auf 0.2.2.
- Oben rechts steht jetzt die Version der SRT-Bibliothek, zum Beispiel «Version 0.2.2 | libsrt 1.5.7 | Peter Aellig».
- Beim Schliessen des Fensters wird die SRT-Bibliothek sauber beendet.
- Die SRT-Anbindung ist jetzt dieselbe Datei wie in fastvideo SRT Sender und SRT Bridge.

## 0.1.22 · 3. Dezember 2026

- SRT läuft jetzt über libsrt 1.5.7 von Haivision statt über gosrt. Die Bibliothek wird als srt.dll mitgeliefert. Lizenz MPL-2.0, mit mbedTLS für die Verschlüsselung.
- Behoben: gosrt verwarf bei grossen 4K-Bildern still Pakete. Die Folge waren Lücken und dauernde Anforderungen von Schlüsselbildern. Gemessen mit 4K50 und 50 Mbit/s: 50 fps, 0 Verluste.
- Caller, Listener auf einem Port oder auf eigenen Ports, Passphrase und Rückweg funktionieren wie bisher.
