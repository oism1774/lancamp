<?php
require '/home/claude/src/pel-rc/vendor/autoload.php';
$app = require '/home/claude/src/pel-rc/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();
use App\Models\{User,Node,Egg,Allocation};
$n = Node::first(); $n->daemon_token_id='testtokenid12345'; $n->daemon_token='tttttttttttttttttttttttttttttttttttttttttttttttttttttttttttttttt'; $n->save();
if (!Egg::where('name','Paper')->exists()) app(App\Services\Eggs\Sharing\EggImporterService::class)->fromContent(file_get_contents('/home/claude/src/eggs-mc/java/paper/egg-paper.yaml'));
$u = User::first();
$t = $u->createToken('lancamp', []);
foreach ([25565,25566] as $p) Allocation::firstOrCreate(['node_id'=>$n->id,'ip'=>'0.0.0.0','port'=>$p]);
file_put_contents('/home/claude/rig/key', $t->accessToken->identifier.$t->plainTextToken);
echo $t->accessToken->identifier.$t->plainTextToken, "\n";
