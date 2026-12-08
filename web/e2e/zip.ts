// SPDX-License-Identifier: Apache-2.0
// A zip and an invented space backup from Confluence, written without a module, for the tests of
// the import (spec 119).
export const ZIP_LOCAL_HEADER = 0x04034b50;
export const LOCAL_HEADER_BYTES = 30;
/** The CRC-32 of a zip entry, so a test can write a zip without a module. */
function crc32(data: Buffer): number {
  let crc = 0xffffffff;
  for (const byte of data) {
    crc ^= byte;
    for (let bit = 0; bit < 8; bit++) crc = (crc >>> 1) ^ (0xedb88320 & -(crc & 1));
  }
  return (crc ^ 0xffffffff) >>> 0;
}

/** Writes a zip of stored entries, as small as a test needs. */
export function writeZip(files: Record<string, string>): Buffer {
  const locals: Buffer[] = [];
  const centrals: Buffer[] = [];
  let offset = 0;
  for (const [name, text] of Object.entries(files)) {
    const body = Buffer.from(text);
    const nameBytes = Buffer.from(name);
    const crc = crc32(body);
    const local = Buffer.alloc(LOCAL_HEADER_BYTES);
    local.writeUInt32LE(ZIP_LOCAL_HEADER, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(body.length, 18);
    local.writeUInt32LE(body.length, 22);
    local.writeUInt16LE(nameBytes.length, 26);
    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(20, 4);
    central.writeUInt16LE(20, 6);
    central.writeUInt32LE(crc, 16);
    central.writeUInt32LE(body.length, 20);
    central.writeUInt32LE(body.length, 24);
    central.writeUInt16LE(nameBytes.length, 28);
    central.writeUInt32LE(offset, 42);
    locals.push(local, nameBytes, body);
    centrals.push(central, nameBytes);
    offset += LOCAL_HEADER_BYTES + nameBytes.length + body.length;
  }
  const directory = Buffer.concat(centrals);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(Object.keys(files).length, 8);
  end.writeUInt16LE(Object.keys(files).length, 10);
  end.writeUInt32LE(directory.length, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...locals, directory, end]);
}

/**
 * An invented space backup from Confluence in CSV form: one space with two pages, of which the
 * child is restricted to a group, and two groups that hold access to the space (spec 119).
 */
export function syntheticBackup(key: string, group = 'Invented readers'): Buffer {
  return writeZip({
    'content_perm_set.csv.gz': 'id,cont_perm_type,content_id\n31,View,12\n',
    'content_perm.csv.gz': `id,cp_type,username,groupname,cps_id\n32,View,,${group},31\n`,
    'spacepermissions.csv.gz':
      'permid,spaceid,permtype,permgroupname,permusername,permalluserssubject,active\n' +
      `41,1,VIEWSPACE,${group},,,t\n42,1,VIEWSPACE,Invented outsiders,,,t\n`,
    'exportDescriptor.properties.gz': '# synthetic\n',
    'spaces.csv.gz': `spaceid,spacename,spacekey,homepage\n1,Invented space,${key},11\n`,
    'content.csv.gz':
      'contentid,contenttype,title,version,creator,creationdate,content_status,spaceid,parentid,child_position\n' +
      '11,PAGE,Invented home,1,k1,2024-03-01 10:00:00,current,1,,0\n' +
      '12,PAGE,Invented child,1,k1,2024-03-01 10:00:00,current,1,11,0\n',
    'user_mapping.csv.gz': 'user_key,username,lower_username,aaid\nk1,invented.user,invented.user,aaid-1\n',
    'bodycontent.csv.gz':
      'bodycontentid,body,contentid,bodytypeid\n' +
      '21,"<p>Home words</p><ac:structured-macro ac:name=""gadget""/>",11,2\n' +
      '22,"<p>Child words</p><ac:structured-macro ac:name=""jira""><ac:parameter ac:name=""key"">INV-1</ac:parameter>' +
      '<ac:parameter ac:name=""serverId"">invented-server</ac:parameter></ac:structured-macro>",12,2\n',
  });
}
