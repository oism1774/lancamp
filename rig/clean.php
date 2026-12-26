<?php
require '/home/claude/src/pel-rc/vendor/autoload.php';
$app = require '/home/claude/src/pel-rc/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();
foreach (App\Models\Server::all() as $s) app(App\Services\Servers\ServerDeletionService::class)->withForce()->handle($s);
echo App\Models\Server::count();
