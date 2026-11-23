from pathlib import Path
import json
import sys
from PIL import Image, ImageDraw, ImageFont

root = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else Path(__file__).resolve().parent
images = root / 'previews' / 'final' if (root / 'previews' / 'final').exists() else root / 'previews'
manifest = json.loads((root / 'manifest.json').read_text(encoding='utf-8'))
for screen in manifest['screens']:
    with Image.open(images / f"{screen['id']}.png") as im:
        expected=(screen['width'],screen['height'])
        assert im.size==expected, (screen['id'],im.size,expected)
font = ImageFont.truetype('C:/Windows/Fonts/msyh.ttc', 18)
small = ImageFont.truetype('C:/Windows/Fonts/msyh.ttc', 14)

def montage(ids, filename, columns, width, gap=24):
    cards=[]
    for sid in ids:
        item=next(s for s in manifest['screens'] if s['id']==sid)
        with Image.open(images/f'{sid}.png') as im:
            expected=(item['width'],item['height'])
            assert im.size==expected, (sid, im.size, expected)
            height=round(im.height*width/im.width)
            thumb=im.convert('RGB').resize((width,height),Image.LANCZOS)
        card=Image.new('RGB',(width,height+46),'#101214')
        card.paste(thumb,(0,0));ImageDraw.Draw(card).text((4,height+10),item['name'],font=font,fill='#d7dcd4')
        cards.append(card)
    rows=(len(cards)+columns-1)//columns
    ch=max(im.height for im in cards)
    canvas=Image.new('RGB',(columns*width+(columns+1)*gap, rows*ch+(rows+1)*gap),'#0a0b0c')
    for i,im in enumerate(cards):canvas.paste(im,(gap+(i%columns)*(width+gap),gap+(i//columns)*(ch+gap)))
    canvas.save(root/'previews'/filename)

desktop=[s['id'] for s in manifest['screens'] if s['id'][0:2].isdigit() and s['id'][:2] not in ['00','10']]
montage(desktop,'desktop-overview.png',3,720)
montage([s['id'] for s in manifest['screens'] if s['id'].startswith('m')],'mobile-overview.png',4,390)
review=['01-conversation','02-takeover','03-files','04-tasks','05-routines','m01-bots','m02-chat','m03-workspace','m04-takeover']
active_ids={s['id'] for s in manifest['screens']}
montage([sid for sid in review if sid in active_ids],'review-overview.png',4,540)
context_desktop=[sid for sid in ['11-bot-menu','12-message-menu','13-user-message-menu','14-delete-bot','15-delete-message'] if sid in active_ids]
context_mobile=[sid for sid in ['m05-bot-menu','m06-message-menu'] if sid in active_ids]
if context_desktop: montage(context_desktop,'context-desktop-overview.png',3,720)
if context_mobile: montage(context_mobile,'context-mobile-overview.png',2,390)
print(f"Verified screenshot dimensions for all {len(manifest['screens'])} active artboards and generated review montages.")
