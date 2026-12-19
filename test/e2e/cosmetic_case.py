"""Provision one trusted grant only in the isolated MySQL fixture."""
from match_e2e import check, compose, post


def run(tokens, ids):
    a, b = tokens
    check(post('/inventory/cosmetics', {}, a)['items'] == [], 'new account owns cosmetics')
    selection = dict(save=True, card=2, home=0)
    post('/profile/themes', selection, a, expected=403)
    check(ids[0].isdigit(), 'invalid owner')
    sql = f"""INSERT INTO player_cosmetic
        (user_id,kind,cosmetic_id,source_id,unlocked_at_unix_millis)
        SELECT id,'card',2,'fixture',UNIX_TIMESTAMP()*1000 FROM users WHERE player_id='{ids[0]}'"""
    compose('exec','-T','mysql','sh','-c',
            'MYSQL_PWD="$MYSQL_PASSWORD" mysql -uplayer duverge -e "$1"', 'fixture', sql)
    check(post('/inventory/cosmetics', {}, a)['items'] == [dict(kind='card', cosmeticId=2)], 'grant')
    check(post('/profile/themes', selection, a)['self']['card'] == 2, 'equip')
    post('/profile/themes', selection, b, expected=403)
    post('/profile/themes', dict(save=True, card=0, home=2), a, expected=403)
    check(post('/players/profile', dict(playerId=ids[0]), b)['card'] == 2, 'public cosmetic')
    check(post('/profile/themes', dict(save=True, card=0, home=0), a)['self']['card'] == 0, 'reset')
    print('PASS cosmetic unlock, account and category isolation, public profile and reset', flush=True)
